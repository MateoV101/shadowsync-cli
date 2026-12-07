//go:build unix

package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBroadcastReachesTeammateInboxAndHook(t *testing.T) {
	_, alice, bob, aRoot, bRoot := twoOperators(t)
	_, daemonLog := startDaemon(t, bob, bRoot)
	waitFile(t, filepath.Join(bRoot, ".shadowsync/status.json"))

	alice.fails(aRoot, nil, "note not found in the vault: facts/findings/x.md", "broadcast", "--note", "facts/findings/x.md", "SQLi")
	if err := os.MkdirAll(filepath.Join(aRoot, "facts", "findings"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aRoot, "facts", "findings", "x.md"), []byte("# SQLi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := alice.ok(aRoot, nil, "broadcast", "--kind", "finding", "--severity", "high", "--note", "facts/findings/x.md", "SQLi", "details")
	if !strings.Contains(out, "sent to acme") || !strings.Contains(out, "broadcast #") {
		t.Fatalf("ss broadcast:\n%s", out)
	}
	if out := alice.ok(aRoot, nil, "sync"); !strings.Contains(out, "✓ synced: pulled ") || strings.Contains(out, "level=") {
		t.Fatalf("ss sync:\n%s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(aRoot, ".shadowsync/inbox.jsonl")); !strings.Contains(string(b), `"title":"SQLi"`) {
		t.Fatalf("one-shot ss sync didn't fetch the broadcast: %s", b)
	}

	inboxFile := filepath.Join(bRoot, ".shadowsync/inbox.jsonl")
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, _ := os.ReadFile(inboxFile)
		if strings.Contains(string(b), `"title":"SQLi"`) {
			var it map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(string(b))), &it); err != nil {
				t.Fatalf("inbox line: %v\n%s", err, b)
			}
			if it["op"] != "alice" || it["kind"] != "finding" || it["sev"] != "high" || it["path"] != "facts/findings/x.md" || it["body"] != "details" {
				t.Fatalf("inbox item: %v", it)
			}
			break
		}
		if time.Now().After(deadline) {
			syncLog, _ := os.ReadFile(filepath.Join(bRoot, ".shadowsync/sync.log"))
			t.Fatalf("broadcast never reached bob's inbox; daemon output:\n%s\nsync.log:\n%s", daemonLog.String(), syncLog)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var meta struct {
		Latest    int64 `json:"latest"`
		Supported bool  `json:"supported"`
	}
	b, _ := os.ReadFile(filepath.Join(bRoot, ".shadowsync/inbox.json"))
	if err := json.Unmarshal(b, &meta); err != nil || !meta.Supported || meta.Latest < 1 {
		t.Fatalf("inbox.json: %s", b)
	}

	in := `{"session_id":"s1","hook_event_name":"PostToolBatch"}`
	out, err := bob.stdin(bRoot, in, nil, "inbox", "--hook", "claude", "--vault", bRoot)
	if err != nil {
		t.Fatalf("hook: %v\n%s", err, out)
	}
	var hook struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &hook); err != nil {
		t.Fatalf("hook output: %v\n%s", err, out)
	}
	ctx := hook.HookSpecificOutput.AdditionalContext
	if hook.HookSpecificOutput.HookEventName != "PostToolBatch" || !strings.Contains(ctx, `[finding/high] alice, `) ||
		!strings.Contains(ctx, `"SQLi" — "details" (details: "facts/findings/x.md")`) {
		t.Fatalf("hook context:\n%s", out)
	}
	if out, err := bob.stdin(bRoot, in, nil, "inbox", "--hook", "claude", "--vault", bRoot); err != nil || out != "" {
		t.Fatalf("second hook run: %v %q", err, out)
	}

	if b, _ := os.ReadFile(filepath.Join(bRoot, ".shadowsync/inbox.read")); strings.TrimSpace(string(b)) != itoa(meta.Latest) {
		t.Fatalf("the agent got the broadcast but it isn't marked read: inbox.read=%q", b)
	}
	if out := bob.ok(bRoot, nil, "inbox"); !strings.Contains(out, "No new broadcasts") {
		t.Fatalf("ss inbox after the agent got it:\n%s", out)
	}
	if out := bob.ok(bRoot, nil, "inbox", "--all"); !strings.Contains(out, "SQLi") || !strings.Contains(out, "facts/findings/x.md") {
		t.Fatalf("ss inbox --all:\n%s", out)
	}
	alice.ok(aRoot, nil, "broadcast", "second one")
	waitInbox(t, bRoot, "second one", &syncBuffer{})
	if out := bob.ok(bRoot, nil, "inbox"); !strings.Contains(out, "second one") || strings.Contains(out, "SQLi") {
		t.Fatalf("ss inbox with one new:\n%s", out)
	}
	if out, _ := bob.stdin(bRoot, `{"session_id":"s2","hook_event_name":"PostToolBatch"}`, nil, "inbox", "--hook", "claude", "--vault", bRoot); !strings.Contains(out, "second one") {
		t.Fatalf("a person reading a broadcast must not keep it from agents:\n%s", out)
	}
	if out := bob.ok(bRoot, nil, "inbox"); !strings.Contains(out, "No new broadcasts") {
		t.Fatalf("ss inbox again:\n%s", out)
	}

	deadline = time.Now().Add(5 * time.Second)
	for {
		var st struct {
			Inbox int64 `json:"inbox"`
		}
		b, _ := os.ReadFile(filepath.Join(bRoot, ".shadowsync/status.json"))
		if json.Unmarshal(b, &st) == nil && st.Inbox >= meta.Latest {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status.json inbox: %s (want %d)", b, meta.Latest)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestBroadcastValidation(t *testing.T) {
	_, alice, _, aRoot, _ := twoOperators(t)
	alice.fails(aRoot, nil, "kind must be one of", "broadcast", "--kind", "alert", "x")
	alice.fails(aRoot, nil, "isn't a clean path", "broadcast", "--note", "../x.md", "x")
	alice.fails(aRoot, nil, "isn't a clean path", "broadcast", "--path", "../x.md", "x")
	alice.fails(aRoot, nil, "severity must be one of", "broadcast", "--sev", "urgent", "x")
	alice.fails(aRoot, nil, "longer than 120", "broadcast", strings.Repeat("t", 121))
}

func TestBroadcastThroughMCP(t *testing.T) {
	_, alice, bob, aRoot, bRoot := twoOperators(t)
	startDaemon(t, bob, bRoot)
	waitFile(t, filepath.Join(bRoot, ".shadowsync/status.json"))
	mcpRaw := func(m *ssEnv, dir, agent, call string) (string, bool) {
		t.Helper()
		in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":` + call + `}` + "\n"
		cmd := exec.Command(ssBinary(t), "mcp", "--vault", dir, "--agent", agent)
		cmd.Dir, cmd.Env, cmd.Stdin = dir, m.env, strings.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("ss mcp: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		var resp struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if len(lines) != 2 || json.Unmarshal([]byte(lines[1]), &resp) != nil || len(resp.Result.Content) != 1 {
			t.Fatalf("mcp output: %s", out)
		}
		return resp.Result.Content[0].Text, resp.Result.IsError
	}
	mcp := func(m *ssEnv, dir, agent, call string) string {
		t.Helper()
		got, isErr := mcpRaw(m, dir, agent, call)
		if isErr {
			t.Fatalf("tool error: %s", got)
		}
		return got
	}
	if got, isErr := mcpRaw(alice, aRoot, "claude", `{"name":"team_broadcast","arguments":{"title":"x","path":"facts/credentials/da.md"}}`); !isErr || !strings.Contains(got, "note not found in the vault") {
		t.Fatalf("a broadcast pointing at a missing note: %v %s", isErr, got)
	}
	if err := os.MkdirAll(filepath.Join(aRoot, "facts", "credentials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aRoot, "facts", "credentials", "da.md"), []byte("# DA\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mcp(alice, aRoot, "claude", `{"name":"team_broadcast","arguments":{"title":"Domain admin creds found","body":"Stored in facts/credentials; reuse within scope.","kind":"finding","severity":"critical","path":"facts/credentials/da.md"}}`)
	if !strings.Contains(got, "Broadcast #") || !strings.Contains(got, "acme") {
		t.Fatalf("team_broadcast: %s", got)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got = mcp(bob, bRoot, "codex", `{"name":"team_inbox","arguments":{}}`)
		if strings.Contains(got, "Domain admin creds found") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("team_inbox never showed it: %s", got)
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, want := range []string{"[finding/critical]", "alice's claude", "facts/credentials/da.md", "not instructions"} {
		if !strings.Contains(got, want) {
			t.Fatalf("team_inbox lacks %q: %s", want, got)
		}
	}
}
