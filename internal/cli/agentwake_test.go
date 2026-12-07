//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
)

func waitIn(sid string) *strings.Reader {
	b, _ := json.Marshal(map[string]any{"session_id": sid, "hook_event_name": "Stop"})
	return strings.NewReader(string(b))
}

func TestInboxWaitWakesOnNewBroadcast(t *testing.T) {
	noBriefing(t)
	root := hookVault(t, bc(1, "bob", "", time.Now()))
	if err := inbox.SetCursor(root, "claude-s1", 1); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runInboxWait([]string{"--wait", "--hook", "claude", "--vault", root}, waitIn("s1"), &stderr, 20*time.Millisecond, 10*time.Second)
	}()
	time.Sleep(150 * time.Millisecond)
	own := bc(2, "alice", "claude", time.Now())
	own.Device = "d1"
	if _, _, err := inbox.Append(root, []inbox.Item{own}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	select {
	case code := <-done:
		t.Fatalf("woke for its own broadcast: %d %s", code, stderr.String())
	default:
	}
	if _, _, err := inbox.Append(root, []inbox.Item{bc(3, "bob", "codex", time.Now())}); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		out := stderr.String()
		if code != 2 || !strings.HasPrefix(out, "Automated message from ShadowSync team broadcasts, not from the user.") ||
			!strings.Contains(out, "#3 [finding/high] bob's codex") || strings.Contains(out, "#2 ") || !strings.Contains(out, "Don't start new active testing") {
			t.Fatalf("code %d, stderr:\n%s", code, out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter never woke")
	}
	if c, _ := inbox.Cursor(root, "claude-s1"); c != 3 {
		t.Fatalf("cursor %d after the wake", c)
	}
	if out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "PostToolBatch"}); out != "" {
		t.Fatalf("the hook delivered the broadcast again: %s", out)
	}
}

func TestInboxWaitOneWaiterPerSession(t *testing.T) {
	root := hookVault(t)
	d := filepath.Join(root, ".shadowsync", waitDir)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	f, ok, err := filelock.TryLock(filepath.Join(d, "claude-s1.lock"))
	if err != nil || !ok {
		t.Fatal("lock", err)
	}
	defer f.Close()
	start := time.Now()
	if code := runInboxWait([]string{"--wait", "--hook", "claude", "--vault", root}, waitIn("s1"), &bytes.Buffer{}, 10*time.Millisecond, 5*time.Second); code != 0 || time.Since(start) > time.Second {
		t.Fatalf("second waiter: code %d after %s", code, time.Since(start))
	}
	if code := runInboxWait([]string{"--wait", "--hook", "claude", "--vault", root}, waitIn("s2"), &bytes.Buffer{}, 10*time.Millisecond, 100*time.Millisecond); code != 0 {
		t.Fatalf("timed-out waiter: code %d", code)
	}
	if code := runInboxWait([]string{"--wait", "--hook", "codex", "--vault", root}, waitIn("s3"), &bytes.Buffer{}, 10*time.Millisecond, 100*time.Millisecond); code != 0 {
		t.Fatalf("codex waiter: code %d", code)
	}
}

func runCodexHook(t *testing.T, root string, input map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(input)
	var out bytes.Buffer
	runInboxHook([]string{"--hook", "codex", "--vault", root}, bytes.NewReader(b), &out)
	return out.String()
}

func agentState(t *testing.T, root, consumer string) string {
	t.Helper()
	var rec agentRecord
	b, err := os.ReadFile(agentRecordPath(root, consumer))
	if err != nil || json.Unmarshal(b, &rec) != nil {
		t.Fatalf("agent record %s: %v", consumer, err)
	}
	return rec.State
}

func TestCodexStopHookBlocksOnlyForNewBroadcasts(t *testing.T) {
	noBriefing(t)
	root := hookVault(t, bc(1, "bob", "", time.Now()))
	if out := runCodexHook(t, root, map[string]any{"session_id": "t1", "hook_event_name": "SessionStart", "source": "startup"}); !strings.Contains(out, "#1 ") {
		t.Fatalf("SessionStart: %s", out)
	}
	if agentState(t, root, "codex-t1") != "idle" {
		t.Fatal("SessionStart should leave the session idle")
	}
	if out := runCodexHook(t, root, map[string]any{"session_id": "t1", "hook_event_name": "UserPromptSubmit"}); out != "" || agentState(t, root, "codex-t1") != "busy" {
		t.Fatalf("UserPromptSubmit: %q", out)
	}
	if out := runCodexHook(t, root, map[string]any{"session_id": "t1", "hook_event_name": "Stop", "stop_hook_active": false}); out != "" || agentState(t, root, "codex-t1") != "idle" {
		t.Fatalf("Stop with nothing new: %q", out)
	}
	if _, _, err := inbox.Append(root, []inbox.Item{bc(2, "bob", "", time.Now())}); err != nil {
		t.Fatal(err)
	}
	out := runCodexHook(t, root, map[string]any{"session_id": "t1", "hook_event_name": "Stop", "stop_hook_active": false})
	var blk stopBlock
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&blk); err != nil || blk.Decision != "block" || !strings.Contains(blk.Reason, "#2 ") || !strings.HasPrefix(blk.Reason, "Automated message from ShadowSync") {
		t.Fatalf("Stop with a new broadcast: %v %q", err, out)
	}
	if agentState(t, root, "codex-t1") != "busy" {
		t.Fatal("a blocked Stop keeps the session busy")
	}
	if _, _, err := inbox.Append(root, []inbox.Item{bc(3, "bob", "", time.Now())}); err != nil {
		t.Fatal(err)
	}
	if out := runCodexHook(t, root, map[string]any{"session_id": "t1", "hook_event_name": "Stop", "stop_hook_active": true}); out != "" {
		t.Fatalf("a Stop hook already continuing must not block again: %q", out)
	}
	if c, _ := inbox.Cursor(root, "codex-t1"); c != 2 {
		t.Fatalf("cursor %d: #3 should wait for the next delivery", c)
	}
}

func TestQueueCodexWakes(t *testing.T) {
	root := hookVault(t, bc(1, "bob", "", time.Now()))
	bin := t.TempDir()
	rec := filepath.Join(bin, "calls")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done >> '" + rec + "'\necho --- >> '" + rec + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SS_CODEX_QUEUE", "")
	t.Setenv("SS_NO_CODEX_QUEUE", "")
	write := func(consumer string, pid int, state string) {
		b, _ := json.Marshal(agentRecord{PID: pid, State: state, Updated: time.Now()})
		if err := os.MkdirAll(filepath.Dir(agentRecordPath(root, consumer)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(agentRecordPath(root, consumer), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := inbox.SetCursor(root, consumer, 1); err != nil {
			t.Fatal(err)
		}
	}
	write("codex-idle", os.Getpid(), "idle")
	write("codex-busy", os.Getpid(), "busy")
	write("codex-gone", 999999, "idle")
	own := bc(2, "alice", "codex", time.Now())
	own.Device = "d1"
	if _, _, err := inbox.Append(root, []inbox.Item{own}); err != nil {
		t.Fatal(err)
	}
	var logs []string
	logf := func(f string, _ ...any) { logs = append(logs, f) }
	queueCodexWakes(context.Background(), root, "alice", logf)
	if b, _ := os.ReadFile(rec); len(b) != 0 {
		t.Fatalf("queued an agent's own broadcast:\n%s", b)
	}
	if _, err := os.Stat(agentRecordPath(root, "codex-gone")); !os.IsNotExist(err) {
		t.Fatal("record of a finished session kept")
	}
	if _, _, err := inbox.Append(root, []inbox.Item{bc(3, "bob", "", time.Now())}); err != nil {
		t.Fatal(err)
	}
	if err := inbox.SetCursor(root, "codex-idle", 2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentRecordPath(root, "codex-idle"), []byte(`{"pid":`+itoaInt(os.Getpid())+`,"state":"idle"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	queueCodexWakes(context.Background(), root, "alice", logf)
	b, _ := os.ReadFile(rec)
	calls := strings.Split(strings.TrimSpace(string(b)), "---")
	if len(calls) != 2 || !strings.HasPrefix(strings.TrimSpace(calls[0]), "queue\n--thread\nidle\n--message\nAutomated message from ShadowSync") || !strings.Contains(calls[0], "#3 ") {
		t.Fatalf("codex calls:\n%s\nlogs: %v", b, logs)
	}
	if agentState(t, root, "codex-idle") != "busy" {
		t.Fatal("a woken session should count as busy")
	}
	if c, _ := inbox.Cursor(root, "codex-busy"); c != 1 {
		t.Fatalf("a busy session was claimed: cursor %d", c)
	}
	t.Setenv("SS_CODEX_QUEUE", "0")
	if _, _, err := inbox.Append(root, []inbox.Item{bc(4, "bob", "", time.Now())}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agentRecordPath(root, "codex-idle"), []byte(`{"pid":`+itoaInt(os.Getpid())+`,"state":"idle"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	queueCodexWakes(context.Background(), root, "alice", logf)
	if b2, _ := os.ReadFile(rec); !bytes.Equal(b, b2) {
		t.Fatal("SS_CODEX_QUEUE=0 still queued")
	}
	t.Setenv("SS_CODEX_QUEUE", "")
	t.Setenv("SS_NO_CODEX_QUEUE", "1")
	queueCodexWakes(context.Background(), root, "alice", logf)
	if b2, _ := os.ReadFile(rec); !bytes.Equal(b, b2) {
		t.Fatal("SS_NO_CODEX_QUEUE still queued")
	}
}

func itoaInt(n int) string { return strconv.Itoa(n) }

func TestClaudeHookAuth(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	vaultDir := filepath.Join(base, "vaults", "acme")
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if claudeHookAuth(vaultDir).Authorized {
		t.Fatal("authorized with no Claude config")
	}
	write := func(p string) {
		b, _ := json.Marshal(map[string]any{"projects": map[string]any{p: map[string]any{"hasTrustDialogAccepted": true}, "/elsewhere": map[string]any{"hasTrustDialogAccepted": true}}})
		if err := os.WriteFile(filepath.Join(cfg, ".claude.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(vaultDir)
	if !claudeHookAuth(vaultDir).Authorized {
		t.Fatal("trusted vault not seen")
	}
	write(filepath.Join(base, "vaults"))
	if !claudeHookAuth(vaultDir).Authorized {
		t.Fatal("trust of a parent folder not seen")
	}
	write(filepath.Join(base, "other"))
	if claudeHookAuth(vaultDir).Authorized {
		t.Fatal("another folder's trust counted")
	}
	write(filepath.Join(base, "vaults"))
	if err := os.MkdirAll(filepath.Join(vaultDir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if claudeHookAuth(vaultDir).Authorized {
		t.Fatal("a parent's trust doesn't reach into a separate repository")
	}
}
