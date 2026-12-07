package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/agentlog"
	"github.com/MateoV101/shadowsync-cli/internal/vault"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func cmdTerminal(ctx context.Context, args []string) error {
	fs := newFlags("terminal")
	noSync := fs.Bool("no-sync", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return extraArgs("terminal", fs.Args()[1:])
	}
	if recordingHere() {
		return errors.New("this terminal is already recorded")
	}
	dir, _ := os.Getwd()
	if fs.NArg() == 1 {
		var err error
		if dir, err = vault.PathFor(fs.Arg(0)); err != nil {
			return err
		}
		if _, err := vault.ReadConfig(dir); err != nil {
			return fmt.Errorf("no folder for %s on this machine yet: run ss open %s first", fs.Arg(0), fs.Arg(0))
		}
	}
	v, err := loadVault(dir)
	if err != nil {
		return errors.New("not inside an engagement folder: cd into one, or run ss terminal <engagement>")
	}

	_ = os.RemoveAll(filepath.Join(v.Root, vaultsync.StateDir, shimDirName))
	role := refreshRole(ctx, v)
	if !*noSync {
		startSync(ctx, v)
	}
	printBanner(v, role)
	code, err := runRecordedShell(ctx, dir, nil, &v, *noSync)
	if err != nil {
		return err
	}
	if code != 0 {
		return &exitError{code: code}
	}
	return nil
}

func printBanner(v vault.Info, role string) {
	recorded := role != "viewer"
	if os.Getenv("SS_NO_BANNER") != "" || !colorFor(os.Stdout) {
		if recorded {
			fmt.Fprintf(os.Stderr, "ShadowSync: terminal recorded (%s, %s). Commands and output are logged to operators/%s/collected/raw/log.\n", v.Engagement, v.Operator, v.Operator)
		} else {
			fmt.Fprintf(os.Stderr, "ShadowSync: %s is read-only for you (viewer); this terminal is not recorded.\n", v.Engagement)
		}
		return
	}
	const (
		bold   = "\x1b[1m"
		dim    = "\x1b[2m"
		orange = "\x1b[38;5;208m"
		green  = "\x1b[38;5;71m"
		reset  = "\x1b[0m"
	)
	status := orange + "● TERMINAL HOOKED" + reset + dim + "  recording commands and output" + reset
	logs := agentlog.LogDir(v.Operator)
	if !recorded {
		status = green + "○ NOT RECORDED" + reset + dim + "  you are a viewer here (read-only)" + reset
		logs = "—"
	}
	side := map[int]string{
		3:  bold + "ShadowSync" + reset + dim + "  terminal" + reset,
		4:  status,
		6:  dim + "engagement  " + reset + v.Engagement,
		7:  dim + "user        " + reset + v.Operator,
		8:  dim + "logged to   " + reset + logs,
		10: dim + "Only commands run inside engagement folders are logged." + reset,
		11: dim + "Type exit to leave." + reset,
	}
	var b strings.Builder
	b.WriteString("\n")
	for i, row := range bannerArt {
		pad := bannerWidth - visibleLen(row)
		b.WriteString("  " + row + strings.Repeat(" ", max(pad, 0)) + "   " + side[i] + "\n")
	}
	b.WriteString("\n")
	fmt.Print(b.String())
}

func visibleLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
	}
	return n
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

const shimDirName = "shims"
