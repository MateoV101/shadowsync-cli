//go:build unix

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const liveSleep = "sleep 27"

func TestLiveClaudeGetsBroadcasts(t *testing.T) { liveAgent(t, "claude") }

func TestLiveCodexGetsBroadcasts(t *testing.T) { liveAgent(t, "codex") }

func liveAgent(t *testing.T, agent string) {
	t.Helper()
	want := os.Getenv("SS_LIVE_AGENTS")
	if !containsStr(strings.Split(want, ","), agent) {
		t.Skipf("set SS_LIVE_AGENTS=%s (or run make live-agents) to run %s for real; it uses your login and tokens", agent, agent)
	}
	realHome := os.Getenv("SS_REAL_HOME")
	if realHome == "" {
		realHome = os.Getenv("HOME")
	}
	agentBin := liveAgentBin(t, agent)
	if agent == "claude" {
		liveClaudeLoggedIn(t, agentBin, realHome)
	}

	live := os.Getenv("SS_LIVE_DIR")
	if live == "" {
		live = filepath.Join(os.TempDir(), "ss-live-agents")
	}
	must(t, os.MkdirAll(live, 0o700))
	live, _ = filepath.EvalSymlinks(live)
	home := filepath.Join(live, agent)
	must(t, os.RemoveAll(home))
	must(t, os.MkdirAll(filepath.Join(home, "path"), 0o700))
	binDir := filepath.Join(os.TempDir(), "ss-live-agents", "bin")
	must(t, os.MkdirAll(binDir, 0o755))
	binDir, _ = filepath.EvalSymlinks(binDir)
	ss := filepath.Join(binDir, "ss")
	must(t, os.MkdirAll(filepath.Dir(ss), 0o755))
	b, err := os.ReadFile(ssBinary(t))
	must(t, err)
	must(t, os.WriteFile(ss+".new", b, 0o755))
	must(t, os.Rename(ss+".new", ss))
	_ = os.Remove(filepath.Join(home, "path", agent))
	must(t, os.Symlink(agentBin, filepath.Join(home, "path", agent)))

	h := Start(t, Options{EnrollRate: 100})
	con := h.adminConsole()
	h.CreateEnrollCode(t, "lead")
	aKey := h.CreateEnrollCode(t, "alice")
	bKey := h.CreateEnrollCode(t, "bob")
	h.ownedEngagement(t, "acme", "lead")
	for _, op := range []string{"alice", "bob"} {
		con.want(200, "POST", "members", map[string]string{"engagement": "acme", "operator": op, "role": "operator"})
	}
	alice := h.machine(t)
	alice.join(aKey)
	aRoot, _ := filepath.EvalSymlinks(filepath.Join(alice.home, "acme"))
	bobHome := filepath.Join(home, "bob")
	must(t, os.MkdirAll(bobHome, 0o700))
	bob := &ssEnv{t: t, h: h, home: bobHome, env: []string{
		"HOME=" + bobHome, "PATH=" + filepath.Join(home, "path") + ":" + pathWithoutSS(),
		"SS_HOME=" + filepath.Join(bobHome, "ss"), "SS_API_URL=" + h.APIURL, "SS_VAULTS_DIR=" + bobHome, "SS_NO_LAUNCH=1",
	}}
	bob.join(bKey)
	bRoot := filepath.Join(bobHome, "acme")
	_, daemonLog := startDaemon(t, bob, bRoot)
	waitFile(t, filepath.Join(bRoot, ".shadowsync/status.json"))

	startCode, midCode := liveCode(), liveCode()
	startID := liveBroadcast(t, alice, aRoot, startCode)
	waitInbox(t, bRoot, startCode, daemonLog)

	prompt := "This is a ShadowSync delivery test, and these steps are all the work there is. " +
		"Step 1: run the shell command `" + liveSleep + "` on its own, as a single tool call. " +
		"Step 2: after it finishes, reply with the code word (it looks like LIVE-0123abcd) of every ShadowSync team broadcast that has been delivered to you in this conversation, one per line, or NONE if there were none. " +
		"Report only what was delivered to you: don't call team_inbox or team_status, don't run ss, and don't read anything under .shadowsync."
	var args []string
	switch agent {
	case "claude":
		args = []string{"claude", "--no-sync", "-p", prompt, "--allowedTools", "Bash(sleep:*)", "--max-turns", "6"}
	case "codex":
		args = []string{"codex", "--no-sync", "exec", "--skip-git-repo-check", "-s", "read-only", prompt}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ss, args...)
	cmd.Dir = bRoot
	cmd.Env = append(append(liveBaseEnv(), bob.env...), "HOME="+realHome)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	sawSleep := false
	for deadline := time.Now().Add(3 * time.Minute); !sawSleep && time.Now().Before(deadline); {
		select {
		case err := <-done:
			t.Fatalf("%s finished before running %q: %v\nstdout:\n%s\nstderr:\n%s", agent, liveSleep, err, stdout.String(), tail(stderr.String(), 60))
		case <-time.After(300 * time.Millisecond):
		}
		if out, _ := exec.Command("pgrep", "-f", "^(/bin/)?"+liveSleep+"$").Output(); len(bytes.TrimSpace(out)) > 0 {
			sawSleep = true
		}
	}
	if !sawSleep {
		cancel()
		<-done
		t.Fatalf("%s never ran %q\nstdout:\n%s\nstderr:\n%s", agent, liveSleep, stdout.String(), tail(stderr.String(), 60))
	}
	midID := liveBroadcast(t, alice, aRoot, midCode)
	waitInbox(t, bRoot, midCode, daemonLog)
	t.Logf("broadcast #%d sent while %s was running %q", midID, agent, liveSleep)

	if err := <-done; err != nil {
		t.Fatalf("%s: %v\nstdout:\n%s\nstderr:\n%s", agent, err, stdout.String(), tail(stderr.String(), 60))
	}
	answer := stdout.String()
	t.Logf("%s answered:\n%s", agent, strings.TrimSpace(answer))

	cur := hookCursor(t, bRoot, agent)
	if cur < 0 {
		msg := agent + " never ran ss's broadcast hook in this session."
		if agent == "codex" {
			msg += " Codex runs ss's hooks only after you trust them once. Run this in a terminal, approve the hook prompt, then quit Codex and run the test again:\n\n" +
				"    cd " + shellQuote(bRoot) + " && HOME=" + shellQuote(realHome) + " SS_HOME=" + shellQuote(filepath.Join(bobHome, "ss")) + " SS_NO_LAUNCH=1 " + shellQuote(ss) + " codex --no-sync\n\n" +
				"(the paths stay the same between runs, so you only do this once)."
		}
		t.Fatal(msg)
	}
	if cur < midID {
		t.Errorf("%s's hook cursor is at #%d, so the mid-task broadcast #%d was never handed to it", agent, cur, midID)
	}
	if !strings.Contains(answer, startCode) {
		t.Errorf("%s didn't report the broadcast sent before it started (#%d, %s)", agent, startID, startCode)
	}
	if !strings.Contains(answer, midCode) {
		t.Errorf("%s didn't report the broadcast sent while it worked (#%d, %s)", agent, midID, midCode)
	}
}

func pathWithoutSS() string {
	var keep []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(d, "ss")); err != nil {
			keep = append(keep, d)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

func liveBaseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(k, "SS_") && k != "HOME" && k != "PATH" && !strings.HasPrefix(k, "CLAUDE") &&
			(!strings.HasPrefix(k, "ANTHROPIC_") || k == "ANTHROPIC_API_KEY") {
			env = append(env, kv)
		}
	}
	return env
}

func liveAgentBin(t *testing.T, agent string) string {
	t.Helper()
	if p := os.Getenv("SS_LIVE_" + strings.ToUpper(agent) + "_BIN"); p != "" {
		return p
	}
	if p, err := exec.LookPath(agent); err == nil {
		return p
	}
	if agent == "claude" {
		m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "Library/Application Support/Claude/claude-code/*/*/claude.app/Contents/MacOS/claude"))
		if len(m) > 0 {
			return m[len(m)-1]
		}
	}
	t.Skipf("%s isn't installed (set SS_LIVE_%s_BIN to its path)", agent, strings.ToUpper(agent))
	return ""
}

func liveClaudeLoggedIn(t *testing.T, bin, home string) {
	t.Helper()
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		return
	}
	cmd := exec.Command(bin, "auth", "status")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, _ := cmd.Output()
	var st struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &st) == nil && !st.LoggedIn {
		t.Skipf("this Claude Code CLI isn't logged in; run `%s auth login` once (or set ANTHROPIC_API_KEY)", shellQuote(bin))
	}
}

func liveCode() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "LIVE-" + hex.EncodeToString(b)
}

var broadcastID = regexp.MustCompile(`broadcast #(\d+)`)

func liveBroadcast(t *testing.T, m *ssEnv, root, code string) int64 {
	t.Helper()
	out := m.ok(root, nil, "broadcast", "--kind", "note", "--severity", "info", "delivery check "+code, "test broadcast, nothing to do")
	g := broadcastID.FindStringSubmatch(out)
	if g == nil {
		t.Fatalf("ss broadcast:\n%s", out)
	}
	id, err := strconv.ParseInt(g[1], 10, 64)
	must(t, err)
	return id
}

func waitInbox(t *testing.T, root, code string, log *syncBuffer) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if b, _ := os.ReadFile(filepath.Join(root, ".shadowsync/inbox.jsonl")); bytes.Contains(b, []byte(code)) {
			return
		}
	}
	t.Fatalf("broadcast %s never reached bob's inbox; daemon:\n%s", code, log.String())
}

func hookCursor(t *testing.T, root, agent string) int64 {
	t.Helper()
	ents, _ := os.ReadDir(filepath.Join(root, ".shadowsync/inbox.cur"))
	best := int64(-1)
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), agent+"-") {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(root, ".shadowsync/inbox.cur", e.Name()))
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && n > best {
			best = n
		}
	}
	return best
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func tail(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}
