//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/vault"

	"golang.org/x/sys/unix"

	"github.com/MateoV101/shadowsync-cli/internal/agentlog"
	"github.com/MateoV101/shadowsync-cli/internal/termrec"
)

func termWidth(f *os.File) int {
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0
	}
	return int(ws.Col)
}

func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}

func recordingHere() bool {
	tty := os.Getenv("SS_REC_TTY")
	if tty == "" {
		return false
	}
	var a, b unix.Stat_t
	if unix.Fstat(int(os.Stdin.Fd()), &a) != nil || unix.Stat(tty, &b) != nil {
		return false
	}
	return a.Rdev == b.Rdev && a.Mode&unix.S_IFMT == unix.S_IFCHR
}

func pickShell() (string, string, error) {
	d, err := config.Launch("terminal")
	if err != nil {
		return "", "", err
	}
	if sh := d.Shell; sh != "" {
		for _, name := range []string{"zsh", "bash"} {
			if filepath.Base(sh) == name {
				if _, err := os.Stat(sh); err == nil {
					return sh, name, nil
				}
			}
		}
		fmt.Fprintf(os.Stderr, "ss terminal: %s (from ss config) isn't usable; using your $SHELL\n", sh)
	}
	user := os.Getenv("SHELL")
	for _, name := range []string{"zsh", "bash"} {
		if filepath.Base(user) == name {
			return user, name, nil
		}
	}
	for _, name := range []string{"zsh", "bash"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, name, nil
		}
	}
	return "", "", nil
}

func shellRC(name string) (env map[string]string, args []string, cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "ss-shell-")
	if err != nil {
		return nil, nil, nil, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	hooks := termrec.Hooks(name)
	write := func(f, s string) {
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, f), []byte(s), 0o600)
		}
	}
	switch name {
	case "zsh":
		user := firstNonEmpty(os.Getenv("ZDOTDIR"), os.Getenv("HOME"))

		load := func(f string) string {
			return "ZDOTDIR=" + shQuote(user) + "\n[ -f \"$ZDOTDIR/" + f + "\" ] && . \"$ZDOTDIR/" + f + "\"\n"
		}
		write(".zshenv", load(".zshenv")+"ZDOTDIR="+shQuote(dir)+"\n")
		write(".zprofile", load(".zprofile")+"ZDOTDIR="+shQuote(dir)+"\n")
		write(".zshrc", load(".zshrc")+hooks)
		write(".zlogin", load(".zlogin"))
		env = map[string]string{"ZDOTDIR": dir}
		args = []string{"-i"}
	case "bash":
		rc := "for __ss_f in \"$HOME/.bash_profile\" \"$HOME/.bashrc\"; do [ -f \"$__ss_f\" ] && { . \"$__ss_f\"; break; }; done\nunset __ss_f\n" + hooks
		write("bashrc", rc)
		args = []string{"--rcfile", filepath.Join(dir, "bashrc"), "-i"}
	}
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	return env, args, cleanup, nil
}

func makeRaw(fd int) (*unix.Termios, error) {
	t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil, err
	}
	old := *t
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB
	t.Cflag |= unix.CS8
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, t); err != nil {
		return nil, err
	}
	return &old, nil
}

func copySize(from, to int) {
	if ws, err := unix.IoctlGetWinsize(from, unix.TIOCGWINSZ); err == nil {
		_ = unix.IoctlSetWinsize(to, unix.TIOCSWINSZ, ws)
	}
}

type recorder struct {
	ctx    context.Context
	mu     sync.Mutex
	vaults map[string]*vault.Info
	synced map[string]bool
	device string
	noSync bool
	nonce  string
}

func (r *recorder) vaultFor(cwd string) *vault.Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.vaults[cwd]; ok {
		return v
	}
	var vp *vault.Info
	if v, err := loadVault(cwd); err == nil {
		vp = &v
	}
	r.vaults[cwd] = vp
	return vp
}

func (r *recorder) log(c termrec.Command) {
	if r.nonce != "" {
		c.Cmd = strings.ReplaceAll(c.Cmd, r.nonce, "<redacted>")
		c.Output = bytes.ReplaceAll(c.Output, []byte(r.nonce), []byte("<redacted>"))
	}
	cmd := strings.TrimSpace(c.Cmd)
	if cmd == "" || cmd == "exit" || cmd == "logout" || agentlog.Trivial(cmd) {
		return
	}
	v := r.vaultFor(c.CWD)
	if v == nil || vault.SavedRole(v.Root) == "viewer" {
		return
	}
	if !r.noSync && !r.synced[v.Root] {
		r.synced[v.Root] = true
		startSync(r.ctx, *v)
	}
	cwd := c.CWD
	if rel, ok := relUnder(v.Root, cwd); ok {
		cwd = filepath.ToSlash(rel)
	}
	exit := c.Exit
	rec := agentlog.Record{TS: c.Start, Operator: v.Operator, Device: r.device, Agent: "human", Cmd: cmd, CWD: cwd, Ms: c.End.Sub(c.Start).Milliseconds()}
	if exit >= 0 {
		rec.Exit = &exit
	}
	var out []byte

	if !(c.FullScreen && tuiCommand(cmd)) && !agentSession(cmd) {
		out = termrec.Clean(c.Output)
		if c.Truncated {
			out = append(out, "\n[truncated by ss]\n"...)
		}
	}
	if _, err := agentlog.Append(v.Root, rec, out); err != nil {
		fmt.Fprintf(os.Stderr, "\r\nss terminal: not logged: %v\r\n", err)
	}
}

func tuiCommand(cmd string) bool {
	f := strings.Fields(cmd)
	for len(f) > 0 && (f[0] == "sudo" || f[0] == "env" || strings.Contains(f[0], "=")) {
		f = f[1:]
	}
	if len(f) == 0 {
		return false
	}
	switch filepath.Base(f[0]) {
	case "vi", "vim", "nvim", "nano", "emacs", "less", "more", "most", "man", "top", "htop", "btop", "watch",
		"tmux", "screen", "mc", "ranger", "lazygit", "tig", "fzf", "msfconsole", "bettercap", "wireshark", "tshark":
		return true
	}
	return false
}

func agentSession(cmd string) bool {
	f := strings.Fields(cmd)
	for len(f) > 0 && strings.Contains(f[0], "=") {
		f = f[1:]
	}
	if len(f) == 0 {
		return false
	}
	switch b := filepath.Base(f[0]); {
	case agentBinary(b):
		return true
	case b == "ss":
		return len(f) > 1 && sessionCommand(f[1])
	}
	return false
}

func randomNonce() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func runRecordedShell(ctx context.Context, dir string, extraEnv map[string]string, v *vault.Info, noSync bool) (int, error) {
	shell, name, err := pickShell()
	if err != nil {
		return 0, err
	}
	if shell == "" {
		return 0, errors.New("recording needs zsh or bash, and neither is installed")
	}
	rcEnv, args, cleanup, err := shellRC(name)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	master, slaveName, err := openPTY()
	if err != nil {
		return 0, fmt.Errorf("opening a terminal: %w", err)
	}
	defer master.Close()
	slave, err := os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return 0, fmt.Errorf("opening a terminal: %w", err)
	}
	stdin := int(os.Stdin.Fd())
	isTTY := false
	if _, err := unix.IoctlGetTermios(stdin, ioctlGetTermios); err == nil {
		isTTY = true
		copySize(stdin, int(master.Fd()))
	}

	nonce := randomNonce()
	set := map[string]string{"SS_REC_NONCE": nonce, "SS_REC_TTY": slaveName, "SS_SHELL": "1", "SS_AGENT": "human"}
	for k, val := range rcEnv {
		set[k] = val
	}
	for k, val := range extraEnv {
		set[k] = val
	}
	var env []string
	if v != nil {
		env = agentEnv(*v, set)
	} else {
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			if _, ok := set[k]; !ok && k != "SS_DEVICE_CODE" {
				env = append(env, kv)
			}
		}
		for k, val := range set {
			env = append(env, k+"="+val)
		}
	}

	cmd := exec.CommandContext(context.WithoutCancel(ctx), shell, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		slave.Close()
		return 0, err
	}
	slave.Close()

	var restoreOnce sync.Once
	restore := func() {}
	if isTTY {
		if old, err := makeRaw(stdin); err == nil {
			restore = func() { restoreOnce.Do(func() { _ = unix.IoctlSetTermios(stdin, ioctlSetTermios, old) }) }
		}
	}
	defer restore()

	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(sigs)
	go func() {
		for s := range sigs {
			if s == syscall.SIGWINCH {
				if isTTY {
					copySize(stdin, int(master.Fd()))
				}
				continue
			}
			restore()
			_ = cmd.Process.Signal(s)
		}
	}()

	rec := &recorder{ctx: ctx, vaults: map[string]*vault.Info{}, synced: map[string]bool{}, device: deviceID(), noSync: noSync, nonce: nonce}
	parser := termrec.NewParser(os.Stdout, nonce, agentlog.MaxOutFile+1)
	parser.OnCommand = rec.log
	go func() { _, _ = io.Copy(master, os.Stdin) }()
	outDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(parser, master)
		close(outDone)
	}()
	werr := cmd.Wait()
	select {
	case <-outDone:
	case <-time.After(500 * time.Millisecond):
		master.Close()
		<-outDone
	}
	_ = parser.Close()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(werr, &ee):
		code = ee.ExitCode()
	case werr != nil:
		return 0, werr
	}
	return code, nil
}

func deviceID() string {
	p, _, err := config.LoadProfile()
	if err != nil {
		return ""
	}
	return p.Device
}

const canPrompt = true
