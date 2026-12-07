package cli

import "testing"

func TestCodexTrustHashMatchesCodex(t *testing.T) {
	got := codexTrustHash(codexHook{Event: "PostToolUse", Command: `"${SS_BIN:-ss}" inbox --hook codex`, Timeout: 5})
	if len(got) != 71 || got[:15] != "sha256:ce5c3741" || got[67:] != "449d" {
		t.Fatalf("hash %s", got)
	}
	if k := codexTrustKey(codexHook{Event: "UserPromptSubmit"}); k != "/<session-flags>/config.toml:user_prompt_submit:0:0" {
		t.Fatalf("key %s", k)
	}
}
