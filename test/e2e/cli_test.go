package e2e

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	ssOnce sync.Once
	ssBin  string
	ssErr  error
)

var coverDir = os.Getenv("SS_E2E_COVERDIR")

func ssBinary(t *testing.T) string {
	t.Helper()
	ssOnce.Do(func() {
		dir, err := os.MkdirTemp("", "ss-bin-") //nolint:usetesting // shared by every test through sync.Once; t.TempDir would vanish with the first test
		if err != nil {
			ssErr = err
			return
		}
		ssBin = filepath.Join(dir, "ss")
		if runtime.GOOS == "windows" {
			ssBin += ".exe"
		}
		args := []string{"build", "-o", ssBin}
		if coverDir != "" {
			if coverDir, err = filepath.Abs(coverDir); err == nil {
				err = os.MkdirAll(coverDir, 0o755)
			}
			if err != nil {
				ssErr = err
				return
			}
			args = append(args, "-cover", "-coverpkg=shadowsync-cli/...")

			_ = os.Setenv("GOCOVERDIR", coverDir) //nolint:usetesting // process-wide on purpose: every ss run of every test
		}
		out, err := exec.Command("go", append(args, "github.com/MateoV101/shadowsync-cli/cmd/ss")...).CombinedOutput()
		if err != nil {
			ssErr = &buildErr{string(out)}
		}
	})
	if ssErr != nil {
		t.Fatalf("building ss: %v", ssErr)
	}
	return ssBin
}

type buildErr struct{ out string }

func (e *buildErr) Error() string { return e.out }

type ssEnv struct {
	t    *testing.T
	h    *Harness
	home string
	env  []string
}

func (h *Harness) machine(t *testing.T) *ssEnv {
	t.Helper()
	home := t.TempDir()

	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "SS_HOME=" + filepath.Join(home, "ss"), "SS_API_URL=" + h.APIURL, "SS_VAULTS_DIR=" + home, "SS_NO_LAUNCH=1"}
	if coverDir != "" {
		ssBinary(t)
		env = append(env, "GOCOVERDIR="+coverDir)
	}
	return &ssEnv{t: t, h: h, home: home, env: env}
}

func twoOperators(t *testing.T) (h *Harness, alice, bob *ssEnv, aRoot, bRoot string) {
	t.Helper()
	h = Start(t, Options{EnrollRate: 100})
	con := h.adminConsole()
	h.CreateEnrollCode(t, "lead")
	aKey := h.CreateEnrollCode(t, "alice")
	bKey := h.CreateEnrollCode(t, "bob")
	h.ownedEngagement(t, "acme", "lead")
	for _, op := range []string{"alice", "bob"} {
		con.want(200, "POST", "members", map[string]string{"engagement": "acme", "operator": op, "role": "operator"})
	}
	alice, bob = h.machine(t), h.machine(t)
	alice.join(aKey)
	bob.join(bKey)
	aRoot, _ = filepath.EvalSymlinks(filepath.Join(alice.home, "acme"))
	bRoot, _ = filepath.EvalSymlinks(filepath.Join(bob.home, "acme"))
	return h, alice, bob, aRoot, bRoot
}

func fakeAgent(t *testing.T, m *ssEnv, name string) (record string) {
	t.Helper()
	bin := filepath.Join(m.home, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	record = filepath.Join(m.home, name+".rec")
	script := "#!/bin/sh\n{ echo \"CWD=$(pwd)\"; for a in \"$@\"; do echo \"ARG=$a\"; done; env | sed 's/^/ENV=/'; } > '" + record + "'\n"
	must(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755))
	for i, kv := range m.env {
		if strings.HasPrefix(kv, "PATH=") {
			m.env[i] = "PATH=" + bin + ":" + strings.TrimPrefix(kv, "PATH=")
		}
	}
	return record
}

func profileJSON(t *testing.T, m *ssEnv) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.home, "ss", "profile.json"))
	must(t, err)
	return string(b)
}

func (m *ssEnv) stdin(dir, input string, extraEnv []string, args ...string) (string, error) {
	m.t.Helper()
	cmd := exec.Command(ssBinary(m.t), args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, m.env...), extraEnv...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func claudePayload(cwd, cmd, stdout string) string {
	b, _ := json.Marshal(map[string]any{
		"session_id": "s1", "cwd": cwd, "hook_event_name": "PostToolUse", "tool_name": "Bash",
		"tool_input":    map[string]any{"command": cmd},
		"tool_response": map[string]any{"stdout": stdout, "stderr": "", "interrupted": false},
	})
	return string(b)
}

func containsStr(s []string, x string) bool {
	for _, v := range s {
		if v == x {
			return true
		}
	}
	return false
}

func errorsAs(err error, target **exec.ExitError) bool {
	return errors.As(err, target)
}

func (m *ssEnv) join(key string) string {
	m.t.Helper()
	out := m.ok(m.home, nil, "login", m.h.EnrollURL, key)
	return out + m.ok(m.home, nil, "open", "acme", "--no-launch")
}

func (m *ssEnv) run(dir string, extraEnv []string, args ...string) (string, error) {
	m.t.Helper()
	cmd := exec.Command(ssBinary(m.t), args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, m.env...), extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (m *ssEnv) ok(dir string, extraEnv []string, args ...string) string {
	m.t.Helper()
	out, err := m.run(dir, extraEnv, args...)
	if err != nil {
		m.t.Fatalf("ss %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (m *ssEnv) fails(dir string, extraEnv []string, want string, args ...string) {
	m.t.Helper()
	out, err := m.run(dir, extraEnv, args...)
	if err == nil {
		m.t.Fatalf("ss %s: expected failure, got\n%s", strings.Join(args, " "), out)
	}
	if !strings.Contains(out, want) {
		m.t.Fatalf("ss %s: want %q in output, got\n%s", strings.Join(args, " "), want, out)
	}
}

func cliEngagement(t *testing.T) (*Harness, *consoleClient, string) {
	t.Helper()
	return cliEngagementOn(t, Start(t, Options{EnrollRate: 100}))
}

func cliEngagementOn(t *testing.T, h *Harness) (*Harness, *consoleClient, string) {
	t.Helper()
	con := h.adminConsole()
	h.CreateEnrollCode(t, "lead")
	key := h.CreateEnrollCode(t, "alice")
	h.ownedEngagement(t, "acme", "lead")
	con.want(200, "POST", "members", map[string]string{"engagement": "acme", "operator": "alice", "role": "operator"})
	return h, con, key
}

func TestCLILoginThenOpen(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)
	m.fails(m.home, nil, "isn't logged in", "open", "acme", "--no-launch")
	out := m.join(key)
	if !strings.Contains(out, "Logged in as alice") || !strings.Contains(out, "acme is ready at "+filepath.Join(m.home, "acme")) {
		t.Fatalf("login/open output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(m.home, "acme", "operators", "alice", "status.md")); err != nil {
		t.Fatal("skeleton not created")
	}

	other := t.TempDir()
	realHome, err := filepath.EvalSymlinks(m.home)
	must(t, err)
	out = m.ok(other, nil, "open", "acme", "--no-launch")
	if strings.Contains(out, "is ready") || !strings.Contains(out, "Folder: "+filepath.Join(realHome, "acme")) {
		t.Fatalf("second open:\n%s", out)
	}

	if out := m.ok(other, nil, "config"); !strings.Contains(out, "acme") || !strings.Contains(out, filepath.Join(realHome, "acme")) {
		t.Fatalf("config:\n%s", out)
	}

	m.fails(m.home, nil, "not on engagement", "open", "globex", "--no-launch")
	if _, err := os.Stat(filepath.Join(m.home, "globex")); err == nil {
		t.Fatal("folder created for an engagement we're not on")
	}

	fi, err := os.Stat(filepath.Join(m.home, "ss", "profile.json"))
	must(t, err)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("profile mode %v", fi.Mode().Perm())
	}
}

func TestCLIVaultsDirConfig(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)

	env := []string{}
	for _, e := range m.env {
		if !strings.HasPrefix(e, "SS_VAULTS_DIR=") {
			env = append(env, e)
		}
	}
	m.env = env
	m.ok(m.home, nil, "login", h.EnrollURL, key)
	m.ok(m.home, nil, "config", "vaults-dir", filepath.Join(m.home, "work"))
	m.ok(m.home, nil, "open", "acme", "--no-launch")
	if _, err := os.Stat(filepath.Join(m.home, "work", "acme", ".shadowsync", "vault.json")); err != nil {
		t.Fatal("vaults-dir not used")
	}
	m2 := h.machine(t)
	m2.env = env[:0:0]
	for _, e := range m.env {
		if strings.HasPrefix(e, "HOME=") || strings.HasPrefix(e, "SS_HOME=") {
			continue
		}
		m2.env = append(m2.env, e)
	}
	m2.env = append(m2.env, "HOME="+m2.home, "SS_HOME="+filepath.Join(m2.home, "ss"))
	m2.ok(m2.home, nil, "login", h.EnrollURL, h.CreateEnrollCode(t, "alice"))
	m2.ok(m2.home, nil, "open", "acme", "--no-launch")
	if _, err := os.Stat(filepath.Join(m2.home, "ShadowSync", "acme", ".shadowsync", "vault.json")); err != nil {
		t.Fatal("default ~/ShadowSync not used")
	}
}

func TestCLILogsInWithEnv(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)
	env := []string{"SS_SERVER=" + h.EnrollURL, "SS_DEVICE_CODE=" + key}
	out := m.ok(m.home, env, "open", "acme", "--no-launch")
	if !strings.Contains(out, "Logged in as alice") {
		t.Fatalf("open output:\n%s", out)
	}

	m2 := h.machine(t)
	env2 := []string{"SS_SERVER=" + h.EnrollURL, "SS_DEVICE_CODE=" + h.CreateEnrollCode(t, "alice")}
	m2.ok(filepath.Join(m.home, "acme"), env2, "sync")

	for _, p := range []string{profileJSON(t, m), profileJSON(t, m2)} {
		if strings.Contains(p, "ssc_") || strings.Contains(p, "api_key\": \"s") {
			t.Fatalf("device code stored in the profile:\n%s", p)
		}
	}
}

func TestCLIKeyWithoutServer(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)
	m.fails(m.home, []string{"SS_DEVICE_CODE=" + key}, "needs a server", "open", "acme")
	m.fails(m.home, nil, "isn't logged in", "whoami")
	m.fails(m.home, nil, "Usage", "login", key)
}

func TestCLIEnvNeverOverridesWorkingProfile(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)
	m.join(key)

	bobKey := h.CreateEnrollCode(t, "bob")
	out := m.ok(m.home, []string{"SS_SERVER=" + h.EnrollURL, "SS_DEVICE_CODE=" + bobKey}, "whoami")
	if !strings.HasPrefix(out, "alice") {
		t.Fatalf("env key swapped identity:\n%s", out)
	}
}

func TestCLINewCodeReplacesLogin(t *testing.T) {
	h, _, key := cliEngagement(t)
	m := h.machine(t)
	m.join(key)

	newKey := h.CreateEnrollCode(t, "alice")
	o := m.ok(m.home, nil, "login", h.EnrollURL, newKey)
	if !strings.Contains(o, "Logged in as alice") {
		t.Fatalf("rotation output:\n%s", o)
	}

	body, pin, _ := strings.Cut(h.CreateEnrollCode(t, "alice"), ".")
	m.fails(m.home, nil, "this device code isn't valid", "login", h.EnrollURL, body[:len(body)-2]+"zz."+pin)
	m.fails(m.home, nil, "isn't a complete device code", "login", h.EnrollURL, body+"."+pin[:32])
	m.fails(m.home, nil, "isn't a complete device code", "login", h.EnrollURL, body[:len(body)-1]+"."+pin)
	if out := m.ok(m.home, nil, "whoami"); !strings.HasPrefix(out, "alice") {
		t.Fatalf("profile damaged by failed login:\n%s", out)
	}
	m.ok(filepath.Join(m.home, "acme"), nil, "sync")
}

func TestCLIHelp(t *testing.T) {
	h := Start(t, Options{})
	m := h.machine(t)
	for args, want := range map[string]string{
		"help":            "Get started",
		"help login":      "ss login ss.example.com",
		"login --help":    "host name or address",
		"eng --help":      "user add <user>",
		"team add -h":     "ss team create red",
		"help terminal":   "recorded terminal",
		"help shell":      "recorded terminal",
		"terminal --help": "Type exit to leave",
	} {
		out := m.ok(m.home, nil, strings.Fields(args)...)
		if !strings.Contains(out, want) || strings.Contains(out, "\x1b[") {
			t.Errorf("ss %s: want %q (and no colour when piped):\n%s", args, want, out)
		}
	}
	out, err := m.run(m.home, nil, "nope")
	if err == nil || !strings.Contains(out, `unknown command "nope"`) || !strings.Contains(out, "ss help") {
		t.Fatalf("unknown command: %v\n%s", err, out)
	}
	m.fails(m.home, nil, "ss login <server> <device code>", "whoami")
}

func scriptRun(t *testing.T, m *ssEnv, dir string, input io.Reader, args ...string) string {
	t.Helper()
	argv := append([]string{ssBinary(t)}, args...)
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("script", append([]string{"-q", "/dev/null"}, argv...)...)
	} else {
		cmd = exec.Command("script", "-qec", strings.Join(argv, " "), "/dev/null")
	}
	cmd.Dir, cmd.Env, cmd.Stdin = dir, append(append([]string{}, m.env...), "NO_COLOR=1", "TERM=xterm-256color"), input
	out, _ := cmd.CombinedOutput()
	return regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`).ReplaceAllString(string(out), "")
}

func TestCLIHomeAndPrompts(t *testing.T) {
	if _, err := exec.LookPath("script"); err != nil || runtime.GOOS == "windows" {
		t.Skip("no script(1)")
	}
	h, _, key := cliEngagement(t)
	m := h.machine(t)

	out := scriptRun(t, m, m.home, typeLines("q"))
	if !strings.Contains(out, "ShadowSync") || !strings.Contains(out, "Not logged in") || !strings.Contains(out, "ss login") {
		t.Fatalf("home (logged out):\n%s", out)
	}

	out = scriptRun(t, m, m.home, typeLines(h.EnrollURL, key), "login")
	if !strings.Contains(out, "Logged in as alice") || strings.Contains(out, key) {
		t.Fatalf("interactive login (key must not be echoed):\n%s", out)
	}

	out = scriptRun(t, m, m.home, typeLines("q"))
	if !strings.Contains(out, "alice @") || !strings.Contains(out, "ss open acme") || !strings.Contains(out, "What next") {
		t.Fatalf("home (logged in):\n%s", out)
	}
	out = scriptRun(t, m, m.home, typeLines("", "q"))
	if !strings.Contains(out, "$ ss open acme") {
		t.Fatalf("enter didn't run the selected command:\n%s", out)
	}

	if out, _ := m.run(m.home, nil); !strings.Contains(out, "Get started") || strings.Contains(out, "What next") {
		t.Fatalf("piped ss:\n%s", out)
	}
	if out := m.ok(m.home, nil, "version"); !strings.HasPrefix(out, "ss ") {
		t.Fatalf("version: %q", out)
	}
}

func TestCLILaunchDefaults(t *testing.T) {
	_, alice, _, aRoot, _ := twoOperators(t)
	alice.ok(aRoot, nil, "config", "claude", "args", "--model", "opus")
	alice.ok(aRoot, nil, "config", "claude", "env", "MY_PROXY=http://127.0.0.1:8080")
	if _, err := alice.run(aRoot, nil, "config", "claude", "env", "SS_DEVICE_CODE=x"); err == nil {
		t.Fatal("SS_* env accepted")
	}
	if _, err := alice.run(aRoot, nil, "config", "terminal", "shell", "/bin/fish"); err == nil {
		t.Fatal("non zsh/bash shell accepted")
	}
	out := alice.ok(aRoot, nil, "config")
	if !strings.Contains(out, "--model opus") || !strings.Contains(out, "MY_PROXY") {
		t.Fatalf("ss config: %s", out)
	}
	var plan struct {
		Bin   string   `json:"bin"`
		Argv  []string `json:"argv"`
		Extra []string `json:"config_env"`
	}
	must(t, json.Unmarshal([]byte(alice.ok(aRoot, nil, "claude", "--dry-run", "-p", "hi")), &plan))
	joined := strings.Join(plan.Argv, " ")
	if !strings.HasSuffix(joined, "--model opus -p hi") || len(plan.Extra) != 1 || plan.Extra[0] != "MY_PROXY" {
		t.Fatalf("plan: %+v", plan)
	}

	if b := alice.ok(aRoot, nil, "codex", "--dry-run"); strings.Contains(b, "opus") {
		t.Fatalf("claude defaults leaked into codex: %s", b)
	}
	alice.ok(aRoot, nil, "config", "claude", "bin", "/nonexistent/claude")
	if _, err := alice.run(aRoot, nil, "claude", "--no-sync"); err == nil {
		t.Fatal("missing configured binary not reported")
	}
	alice.ok(aRoot, nil, "config", "claude", "reset")
	if out := alice.ok(aRoot, nil, "config"); strings.Contains(out, "opus") {
		t.Fatalf("reset kept defaults: %s", out)
	}
}

func TestCLIDispatch(t *testing.T) {
	h := Start(t, Options{})
	m := h.machine(t)
	code := func(err error) int {
		var ee *exec.ExitError
		if errorsAs(err, &ee) {
			return ee.ExitCode()
		}
		return 0
	}
	for _, c := range []struct {
		args string
		code int
		want string
	}{
		{"", 2, "Get started"},
		{"nope", 2, `unknown command "nope"`},
		{"version", 0, "ss "}, {"--version", 0, "ss "}, {"-v", 2, `unknown command "-v"`},
		{"help", 0, "Get started"}, {"-h", 0, "Get started"}, {"--help", 0, "Get started"},
		{"help nope", 2, `no help for "nope"`},
		{"nope --help", 2, `unknown command "nope"`},
		{"help codex", 0, "ss claude [--vault <folder>]"},
		{"help team list", 0, "Teams and their members"},
		{"shell --help", 0, "Type exit to leave"},
		{"team --help", 0, "who is doing what"},
		{"team list --help", 0, "Teams and their members"},
		{"open --bogus", 2, "unknown option --bogus"},
		{"inbox --bogus", 2, "Usage: ss inbox"},
		{"sync --interval nope", 2, "invalid value"},
		{"init acme", 2, "unknown command"},
		{"eng add bob", 2, `unknown subcommand "add"`},
		{"eng", 2, "missing subcommand"},
		{"eng list x", 2, `unexpected argument "x"`},
		{"broadcast", 2, "missing <title>"},
		{"broadcast --severity bad t", 2, "severity must be one of"},
		{"hooks", 2, "missing subcommand"},
		{"whoami x", 2, `unexpected argument "x"`},
		{"status x", 2, `unexpected argument "x"`},
		{"team delete red", 2, "--yes"},
		{"config claude args -h", 0, "Saved claude defaults"},
		{"config claude --json", 0, `"args": [`},
		{"team", 1, "not inside an engagement folder"},
		{"team list", 1, "isn't logged in"},
		{"user", 2, "Usage: ss user create"},
		{"terminal a b", 2, "Usage: ss terminal"},
		{"status", 1, "not inside an engagement folder"},
		{"config bogus", 2, "Usage: ss config"},

		{"claude --help", 1, "not inside an engagement folder"},
		{"codex -h", 1, "not inside an engagement folder"},
		{"mcp --help", 0, "The ss-team MCP server"},
		{"help mcp", 0, "ss mcp [--vault <folder>]"},
		{"hook", 0, ""},
		{"logout typo", 2, `unexpected argument "typo"`},
		{"logout", 0, "Logged out"},
	} {
		out, err := m.run(m.home, nil, strings.Fields(c.args)...)
		if got := code(err); got != c.code || !strings.Contains(out, c.want) {
			t.Errorf("ss %s: exit %d (want %d), output:\n%s\nwant it to contain %q", c.args, got, c.code, out, c.want)
		}
	}
}

func TestCLIDeviceCodeFromConsoleWorksOnce(t *testing.T) {
	h, con, _ := cliEngagement(t)
	out := con.want(201, "POST", "users/alice/enroll-codes", map[string]any{"device_name": "laptop"})
	code := out["code"].(string)
	if !strings.HasPrefix(code, "ssc_") || !strings.Contains(out["command"].(string), "ss login ") {
		t.Fatalf("console code: %v", out)
	}
	m := h.machine(t)
	if o := m.ok(m.home, nil, "login", h.EnrollURL, code); !strings.Contains(o, "Logged in as alice") || strings.Contains(o, code) {
		t.Fatalf("login:\n%s", o)
	}
	m.ok(m.home, nil, "open", "acme", "--no-launch")
	root := filepath.Join(m.home, "acme")
	must(t, os.WriteFile(filepath.Join(root, "operators/alice/assets/n.md"), []byte("# note\n"), 0o644))
	if o := m.ok(root, nil, "sync"); !strings.Contains(o, "pushed 1") {
		t.Fatalf("sync:\n%s", o)
	}
	if p := profileJSON(t, m); strings.Contains(p, "ssc_") {
		t.Fatalf("code stored:\n%s", p)
	}
	other := h.machine(t)
	other.fails(other.home, nil, "already used", "login", h.EnrollURL, code)
	o, _ := other.run(other.home, nil, "login", h.EnrollURL, code)
	if !strings.Contains(o, "Account → Devices → Add device") || strings.Contains(o, code) {
		t.Fatalf("used-code message:\n%s", o)
	}

	late := h.CreateEnrollCode(t, "alice")
	h.Advance(20 * time.Minute)
	other.fails(other.home, nil, "has expired", "login", h.EnrollURL, late)
}

func TestCLIRenewsCertificateWithoutTheCode(t *testing.T) {

	h, _, code := cliEngagementOn(t, Start(t, Options{EnrollRate: 100, ClientTTL: 4 * time.Minute}))
	m := h.machine(t)
	m.join(code)
	h.Advance(2 * time.Hour)
	certPath := filepath.Join(m.home, "ss", "cert.pem")
	before, err := os.ReadFile(certPath)
	must(t, err)
	if o := m.ok(m.home, nil, "whoami"); !strings.HasPrefix(o, "alice") {
		t.Fatalf("whoami:\n%s", o)
	}
	after, err := os.ReadFile(certPath)
	must(t, err)
	if string(after) == string(before) {
		t.Fatal("certificate not renewed")
	}
	root := filepath.Join(m.home, "acme")
	m.ok(root, nil, "sync")
	if p := profileJSON(t, m); strings.Contains(p, "ssc_") {
		t.Fatalf("code stored:\n%s", p)
	}

	var p struct{ Operator, Device string }
	must(t, json.Unmarshal([]byte(profileJSON(t, m)), &p))
	must(t, h.Admin.Revoke(ctx, p.Operator, p.Device))
	o, err := m.run(root, nil, "sync")
	if err == nil || !strings.Contains(o, "This device needs to be re-linked to ShadowSync") || !strings.Contains(o, "Add device") {
		t.Fatalf("revoked device sync: %v\n%s", err, o)
	}
}
