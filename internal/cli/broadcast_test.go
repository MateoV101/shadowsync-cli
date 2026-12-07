package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func hookVault(t *testing.T, items ...inbox.Item) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("SS_HOME", home)
	t.Setenv("SS_VAULT", "")
	if err := os.WriteFile(filepath.Join(home, "profile.json"), []byte(`{"operator":"alice","device":"d1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".shadowsync"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := vault.WriteConfig(root, vault.Config{Engagement: "acme", Operator: "alice"}); err != nil {
		t.Fatal(err)
	}
	if len(items) > 0 {
		if _, _, err := inbox.Append(root, items); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func bc(id int64, op, agent string, at time.Time) inbox.Item {
	return inbox.Item{ID: id, TS: at.UTC().Format(time.RFC3339), Op: op, Device: "d9", Agent: agent, Kind: "finding", Sev: "high",
		Title: "title " + op, Body: "body", Path: "facts/findings/x.md"}
}

func hook(t *testing.T, root string, input map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(input)
	var out bytes.Buffer
	runInboxHook([]string{"--hook", "claude", "--vault", root}, bytes.NewReader(b), &out)
	return out.String()
}

func hookContextOf(t *testing.T, out string) hookContext {
	t.Helper()
	var o hookOutput
	dec := json.NewDecoder(strings.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&o); err != nil {
		t.Fatalf("hook output %q: %v", out, err)
	}
	return o.HookSpecificOutput
}

func TestInboxHookEmptyPrintsNothing(t *testing.T) {
	noBriefing(t)
	root := hookVault(t)
	for _, ev := range []string{"SessionStart", "PostToolBatch", "UserPromptSubmit"} {
		if out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": ev, "source": "startup"}); out != "" {
			t.Fatalf("%s on an empty inbox: %q", ev, out)
		}
	}

	for _, in := range []string{"", "not json", `{"hook_event_name":"PostToolBatch"}`, `{"session_id":"..","hook_event_name":"X"}`, `{"session_id":"s","hook_event_name":"a b"}`} {
		var out bytes.Buffer
		runInboxHook([]string{"--hook", "claude", "--vault", root}, strings.NewReader(in), &out)
		if out.Len() != 0 {
			t.Fatalf("input %q: %q", in, out.String())
		}
	}
	var out bytes.Buffer
	runInboxHook([]string{"--hook", "gemini", "--bogus"}, strings.NewReader(`{"session_id":"s1","hook_event_name":"X"}`), &out)
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}

func TestInboxHookCursor(t *testing.T) {
	noBriefing(t)
	now := time.Now()
	root := hookVault(t, bc(1, "bob", "", now.Add(-48*time.Hour)), bc(2, "bob", "codex", now.Add(-time.Hour)))

	out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "SessionStart", "source": "startup"})
	hc := hookContextOf(t, out)
	if hc.HookEventName != "SessionStart" || !strings.HasPrefix(hc.AdditionalContext, inbox.RenderHeader) ||
		!strings.Contains(hc.AdditionalContext, `#2 [finding/high] bob's codex`) || strings.Contains(hc.AdditionalContext, "#1 ") {
		t.Fatalf("SessionStart: %+v", hc)
	}
	if c, _ := inbox.Cursor(root, "claude-s1"); c != 2 {
		t.Fatalf("cursor after SessionStart: %d", c)
	}
	if out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "PostToolBatch"}); out != "" {
		t.Fatalf("nothing new: %q", out)
	}

	if _, _, err := inbox.Append(root, []inbox.Item{bc(3, "carol", "claude", now)}); err != nil {
		t.Fatal(err)
	}
	hc = hookContextOf(t, hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "PostToolBatch"}))
	if hc.HookEventName != "PostToolBatch" || !strings.Contains(hc.AdditionalContext, "#3 ") || strings.Contains(hc.AdditionalContext, "#2 ") {
		t.Fatalf("PostToolBatch: %+v", hc)
	}
	if out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "PostToolBatch"}); out != "" {
		t.Fatalf("second time: %q", out)
	}

	if hc := hookContextOf(t, hook(t, root, map[string]any{"session_id": "s2", "hook_event_name": "PostToolBatch"})); !strings.Contains(hc.AdditionalContext, "#2 ") || !strings.Contains(hc.AdditionalContext, "#3 ") {
		t.Fatalf("other session: %+v", hc)
	}

	if hc := hookContextOf(t, hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "SessionStart", "source": "resume"})); !strings.Contains(hc.AdditionalContext, "#3 ") {
		t.Fatalf("resume: %+v", hc)
	}
}

func TestInboxHookSkipsOwnAndAddsBriefing(t *testing.T) {
	noBriefing(t)
	now := time.Now()
	own := bc(1, "alice", "claude", now)
	own.Device = "d1"
	root := hookVault(t, own)
	if out := hook(t, root, map[string]any{"session_id": "s1", "hook_event_name": "SessionStart", "source": "startup"}); out != "" {
		t.Fatalf("own broadcast: %q", out)
	}
	old := briefing
	t.Cleanup(func() { briefing = old })
	briefing = func(_, me, eng string, _ time.Time) string { return "BRIEF " + me + " " + eng }
	hc := hookContextOf(t, hook(t, root, map[string]any{"session_id": "s2", "hook_event_name": "SessionStart", "source": "clear"}))
	if hc.AdditionalContext != "BRIEF alice acme" {
		t.Fatalf("briefing alone: %q", hc.AdditionalContext)
	}
	if _, _, err := inbox.Append(root, []inbox.Item{bc(2, "alice", "codex", now)}); err != nil {
		t.Fatal(err)
	}
	hc = hookContextOf(t, hook(t, root, map[string]any{"session_id": "s3", "hook_event_name": "SessionStart", "source": "startup"}))
	if !strings.HasPrefix(hc.AdditionalContext, "BRIEF alice acme\n\n"+inbox.RenderHeader) || !strings.Contains(hc.AdditionalContext, "alice's codex (you)") {
		t.Fatalf("briefing then broadcasts: %q", hc.AdditionalContext)
	}

	hc = hookContextOf(t, hook(t, root, map[string]any{"session_id": "s4", "hook_event_name": "SessionStart", "source": "compact"}))
	if strings.Contains(hc.AdditionalContext, "BRIEF") {
		t.Fatalf("briefing on compact: %q", hc.AdditionalContext)
	}
}

func TestReadHookInputLarge(t *testing.T) {
	big := `{"session_id":"s1","cwd":"/x","hook_event_name":"PostToolBatch","tool_response":"` + strings.Repeat("x", 3<<20) + `"}`
	r := strings.NewReader(big)
	in, err := readHookInput(r)
	if err != nil || in.SessionID != "s1" || in.Event != "PostToolBatch" || in.Cwd != "/x" {
		t.Fatalf("%+v %v", in, err)
	}
	if r.Len() != 0 {
		t.Fatalf("stdin not drained: %d left", r.Len())
	}
}

type fakeLister struct {
	n      int64
	status int
	calls  []string
}

func (f *fakeLister) ListBroadcasts(_ context.Context, _ string, after int64, limit int) (client.BroadcastPage, error) {
	f.calls = append(f.calls, strconv.FormatInt(after, 10)+":"+strconv.Itoa(limit))
	if f.status != 0 {
		return client.BroadcastPage{}, &client.APIError{Status: f.status, Message: "nope"}
	}
	p := client.BroadcastPage{Latest: f.n, Broadcasts: []client.Broadcast{}}
	from := after + 1
	if after < 0 {
		from = max(f.n-int64(limit)+1, 1)
	}
	for id := from; id <= f.n && len(p.Broadcasts) < limit; id++ {
		p.Broadcasts = append(p.Broadcasts, client.Broadcast{ID: id, Operator: "bob", Kind: "note", Severity: "info", Title: "t", CreatedAt: time.Now()})
	}
	return p, nil
}

func TestInboxFetcher(t *testing.T) {
	root := t.TempDir()
	f := &fakeLister{n: 450}
	var seen int64
	fe := &inboxFetcher{root: root, eng: "acme", list: func() broadcastLister { return f }, onLatest: func(n int64) { seen = n }}
	ctx := context.Background()

	if err := fe.fetch(ctx); err != nil {
		t.Fatal(err)
	}
	got := inbox.ReadAfter(root, 0)
	if len(got) != 20 || got[0].ID != 431 || seen != 450 || strings.Join(f.calls, ",") != "-1:20" {
		t.Fatalf("fresh: %d items from %d, seen %d, calls %v", len(got), got[0].ID, seen, f.calls)
	}
	m := inbox.State(root)
	if !m.Supported || m.Latest != 450 || m.Fetched == "" {
		t.Fatalf("state %+v", m)
	}

	f.n, f.calls = 1000, nil
	if err := fe.fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.calls, ",") != "450:200,650:200,850:200" || inbox.Latest(root) != 1000 {
		t.Fatalf("paging: calls %v, latest %d", f.calls, inbox.Latest(root))
	}

	f.status = http.StatusNotFound
	if err := fe.fetch(ctx); client.StatusOf(err) != http.StatusNotFound {
		t.Fatalf("404: %v", err)
	}
	if m := inbox.State(root); m.Supported || m.Latest != 1000 {
		t.Fatalf("after 404: %+v", m)
	}

	f.status = http.StatusBadGateway
	if err := fe.fetch(ctx); err == nil {
		t.Fatal("502 ignored")
	}
	if m := inbox.State(root); m.Supported {
		t.Fatalf("after 502: %+v", m)
	}
}

func TestBroadcastErrors(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusNotFound:        "doesn't support broadcasts yet (it needs an update)",
		http.StatusForbidden:       "only its operators and owners",
		http.StatusTooManyRequests: "wait a minute",
		http.StatusLocked:          "archived",
		http.StatusBadRequest:      "refused the broadcast: nope",
	} {
		if err := broadcastErr(&client.APIError{Status: status, Message: "nope"}, "acme"); !strings.Contains(err.Error(), want) {
			t.Errorf("%d: %v", status, err)
		}
	}
	other := errors.New("boom")
	if !errors.Is(broadcastErr(other, "acme"), other) {
		t.Fatal("other errors pass through")
	}
}

func TestBroadcastValidatesLocally(t *testing.T) {
	root := hookVault(t)
	t.Setenv("SS_VAULT", root)
	for _, args := range [][]string{
		{"--kind", "alert", "t"},
		{"--severity", "urgent", "t"},
		{"--sev", "urgent", "t"},
		{"--agent", "gemini", "t"},
		{"--note", "../x.md", "t"},
		{"--path", "../x.md", "t"},
		{strings.Repeat("x", 121)},
		{"t", strings.Repeat("x", 1001)},
	} {
		err := cmdBroadcast(context.Background(), args)
		var he hinter
		if !errors.As(err, &he) || !strings.Contains(strings.Join(he.Hints(), " "), "ss help broadcast") || exitCode(err) != 2 {
			t.Errorf("%v: %v", args, err)
		}
	}
	if err := cmdBroadcast(context.Background(), nil); exitCode(err) != 2 || !strings.Contains(err.Error(), "missing <title>") {
		t.Fatalf("no title: %v", err)
	}
	if err := cmdBroadcast(context.Background(), []string{"--note", "facts/nope.md", "t"}); err == nil || err.Error() != "note not found in the vault: facts/nope.md" {
		t.Fatalf("missing note: %v", err)
	}
	if got := vaultRel(root, filepath.Join(root, "facts", "x.md")); got != "facts/x.md" {
		t.Fatalf("vaultRel %q", got)
	}
}

func noBriefing(t *testing.T) {
	t.Helper()
	old := briefing
	t.Cleanup(func() { briefing = old })
	briefing = func(string, string, string, time.Time) string { return "" }
}

func TestRecentBroadcastsForTeam(t *testing.T) {
	now := time.Now()
	root := hookVault(t, bc(1, "bob", "", now.Add(-48*time.Hour)), bc(2, "bob", "codex", now.Add(-time.Hour)), bc(3, "alice", "", now))
	out := recentBroadcasts(root, "alice", now)
	if !strings.HasPrefix(out, inbox.RenderHeader) || strings.Contains(out, "#1 ") || !strings.Contains(out, "#2 ") || !strings.Contains(out, "#3 ") {
		t.Fatalf("recent broadcasts:\n%s", out)
	}
	if recentBroadcasts(hookVault(t), "alice", now) != "" {
		t.Fatal("no broadcasts should print nothing")
	}
}
