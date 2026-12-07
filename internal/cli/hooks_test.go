package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMergeHooksKeepsUserHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"permissions":{"deny":["x"]},"hooks":{
	  "PostToolUse":[
	    {"matcher":"Bash","hooks":[{"type":"command","command":"my-guard"},{"type":"command","command":"'/old/ss' hook claude --vault '/v'"}]},
	    {"hooks":[{"type":"command","command":"'/old/ss' inbox --hook claude --vault '/v'"}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"notify-send done"}]}],
	  "SessionStart":[{"hooks":[{"type":"command","command":"echo inbox --hook is a phrase"}]}]}}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	specs := []hookSpec{{Event: "PostToolBatch", Command: "'/new/ss' inbox --hook claude --vault '/v'", Timeout: 5}}
	for range 2 {
		if err := mergeHooks(path, specs, nil); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	hooks := doc["hooks"].(map[string]any)
	want := map[string]any{
		"PostToolUse":   []any{map[string]any{"matcher": "Bash", "hooks": []any{map[string]any{"type": "command", "command": "my-guard"}}}},
		"Stop":          []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "notify-send done"}}}},
		"SessionStart":  []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo inbox --hook is a phrase"}}}},
		"PostToolBatch": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "'/new/ss' inbox --hook claude --vault '/v'", "timeout": float64(5)}}}},
	}
	if !reflect.DeepEqual(hooks, want) {
		got, _ := json.MarshalIndent(hooks, "", " ")
		t.Fatalf("hooks:\n%s", got)
	}
	if doc["permissions"] == nil {
		t.Fatal("other settings dropped")
	}

	link := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := mergeHooks(link, specs, nil); err == nil {
		t.Fatal("symlink followed")
	}
}

func TestCodexUserHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if got := codexUserHooks(); got != nil {
		t.Fatalf("no config: %v", got)
	}
	cfg := "model = \"x\"\n[[hooks.SessionStart]]\nhooks = []\n[hooks]\nPostToolUse = []\n[mcp_servers.x]\nUserPromptSubmit = 1\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := codexUserHooks(); !reflect.DeepEqual(got, []string{"SessionStart", "PostToolUse"}) {
		t.Fatalf("got %v", got)
	}
}

func TestIsOurHookCommand(t *testing.T) {
	for c, want := range map[string]bool{
		"'/old/ss' inbox --hook claude --vault '/v'":             true,
		"'/old/ss' hook claude --vault '/v'":                     true,
		shQuote(selfPath()) + " inbox --hook codex --vault '/v'": true,
		"my-tool hook claude --vault /v":                         false,
		"'/usr/bin/my-ss-wrapper' hook x --vault /v":             false,
		"'/old/ss' inbox --hook claude":                          false,
		"echo inbox --hook is a phrase --vault x":                false,
	} {
		if got := isOurHookCommand(c); got != want {
			t.Errorf("isOurHookCommand(%q) = %v", c, got)
		}
	}
}
