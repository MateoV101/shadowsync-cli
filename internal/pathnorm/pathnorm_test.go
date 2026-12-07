package pathnorm

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestClean(t *testing.T) {
	t.Parallel()
	ok := map[string]string{
		"shared/hosts/10.0.0.5/10.0.0.5.md": "shared/hosts/10.0.0.5/10.0.0.5.md",
		"operators/alice/notes/a b.md":      "operators/alice/notes/a b.md",

		"operators/alice/café.md": "operators/alice/café.md",
		".hidden-but-ok.md":        ".hidden-but-ok.md",
	}
	for in, want := range ok {
		got, err := Clean(in)
		if err != nil || got != want {
			t.Errorf("Clean(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "/etc/passwd", "../x", "a/../b", "a/./b", "a//b", "a/", "a\\b",
		"a\x00b", "a\nb", "a\x7fb", "\xff\xfe", "a/b.", "a/b ", strings.Repeat("a", 256),
		strings.Repeat("a/", 600) + "x", strings.Repeat("a/", MaxDepth) + "x",
	}
	for _, in := range bad {
		if got, err := Clean(in); err == nil {
			t.Errorf("Clean(%q) = %q, want error", in, got)
		}
	}
}

func TestMaxDepth(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("d/", MaxDepth-1) + "x.md"
	if got, err := Clean(deep); err != nil || got != deep {
		t.Fatalf("%d levels refused: %v", MaxDepth, err)
	}
	_, err := Clean("d/" + deep)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "more than 32 levels deep") {
		t.Fatalf("%d levels: %v", MaxDepth+1, err)
	}
}

func TestFoldStable(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"facts/cafe\u200c\u0301.md", "facts/\u01f0.md", "facts/\u0390.md", "facts/A\ufe0f\u030a.md", "facts/ß.md"} {
		f := Fold(p)
		if Fold(f) != f || norm.NFC.String(f) != f {
			t.Errorf("Fold(%q) = %q is not a fixed point in NFC", p, f)
		}
	}
}

func TestFoldCollision(t *testing.T) {
	t.Parallel()
	a, _ := Clean("shared/Note.md")
	b, _ := Clean("shared/note.md")
	if Fold(a) != Fold(b) {
		t.Fatal("expected case-fold collision")
	}
}

func TestIgnored(t *testing.T) {
	t.Parallel()
	for _, p := range []string{".obsidian/app.json", ".claude/skills/x/SKILL.md", ".codex", ".trash/x.md",
		".agents/skills/x/SKILL.md", ".mcp.json", "CLAUDE.md", "AGENTS.md",
		"operators/bob/CLAUDE.md", "operators/bob/notes/agents.md", "shared/hosts/Claude.MD",
		"operators/bob/.claude/skills/evil/SKILL.md", "shared/.codex/hooks.json", "operators/bob/x/.agents",
		"operators/bob/CLAUDE.local.md", "operators/bob/AGENTS.override.md", "shared/.mcp.json"} {
		if !Ignored(p) {
			t.Errorf("%q should be ignored", p)
		}
	}
	for _, p := range []string{"shared/.obsidian-notes.md", "operators/alice/.obsidian.md",
		"operators/alice/notes/claude-findings.md", "shared/agents/x.md", "operators/alice/agents/20260101-claude-session--alice.md",
		"operators/alice/notes/.claude.md", "shared/findings/mcp.json"} {
		if Ignored(p) {
			t.Errorf("%q should not be ignored", p)
		}
	}
}

func TestValidNames(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"alice", "bob-2", "op_x"} {
		if !ValidOperator(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []string{"", "Alice", "-a", "a/b", "a.b", "..", strings.Repeat("a", 33)} {
		if ValidOperator(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func FuzzClean(f *testing.F) {
	for _, s := range []string{"a/b", "../x", "a\x00", "shared/Note.md", "a/./b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out, err := Clean(in)
		if err != nil {
			return
		}

		if strings.HasPrefix(out, "/") || strings.Contains(out, "//") || strings.ContainsRune(out, 0) {
			t.Fatalf("accepted unsafe %q -> %q", in, out)
		}
		for _, seg := range strings.Split(out, "/") {
			if seg == ".." || seg == "." || seg == "" {
				t.Fatalf("accepted dot/empty segment %q -> %q", in, out)
			}
		}

		again, err := Clean(out)
		if err != nil || again != out {
			t.Fatalf("not idempotent: %q -> %q -> %q (%v)", in, out, again, err)
		}
	})
}

func TestWindowsAndInjectionNames(t *testing.T) {
	t.Parallel()
	for _, p := range []string{
		"operators/bob/CLAUDE.md::$DATA", "operators/bob/.claude::$INDEX_ALLOCATION/settings.json",
		"facts/CON", "facts/nul.md", "facts/Com1.txt", "facts/a<b.md", "facts/what?.md",
		"facts/\u202egnp.md", "facts/x\u2066y.md",
	} {
		if _, err := Clean(p); err == nil {
			t.Errorf("Clean(%q) accepted", p)
		}
	}
	for _, p := range []string{"facts/.shadowsync/vault.json", "facts/.git/config", "operators/bob/x/.GIT/HEAD",
		"facts/.hg/hgrc", "facts/.svn/entries", "facts/.gemini/settings.json", "facts/.cursor/rules",
		"x/.github/copilot-instructions.md", "facts/.cursorrules", "facts/.gitmodules"} {
		if !Ignored(p) {
			t.Errorf("Ignored(%q) = false", p)
		}
	}
	for _, p := range []string{"facts/console.md", "facts/git-notes.md", "facts/assets/hosts/10.0.0.5.md", "facts/.gitignore"} {
		if _, err := Clean(p); err != nil || Ignored(p) {
			t.Errorf("%q should sync: %v", p, err)
		}
	}
}

func TestShortAndIgnorableAliases(t *testing.T) {
	t.Parallel()
	for _, p := range []string{
		"OBSIDI~1/plugins/x/main.js", "operators/bob/CLAUDE~1/settings.json", "operators/bob/CLAUDE~1.MD",
		"MCP~1.JSO", "operators/bob/COPILO~1.MD", "facts/OB1A2B~1/x.md", "facts/AGENT~12.md",
		".obs\u200cidian/plugins/x/main.js", "operators/bob/.cla\u200dude/settings.json",
		"operators/bob/CLAUDE\ufeff.md", "facts/.g\u206ait/config",
		".obs\u0131d\u0131an/plugins/x/main.js", "OBS\u0131D\u0131~1/x.js", "operators/bob/.cl\u00adaude/settings.json",
		"operators/bob/CLAUDE\ufe0f.md", "operators/bob/.mcp\u200b.json", "facts/sub/.obsidian/plugins/x/main.js",
	} {
		if c, err := Clean(p); err == nil && !Ignored(c) {
			t.Errorf("%q is neither rejected nor ignored", p)
		}
	}
	for _, p := range []string{
		"facts/notes~draft.md", "facts/backup~1.markdown", "facts/a-very-long~1.md", "facts/~1.md.bak",
		"facts/team-\U0001F469\u200d\U0001F4BB.md", "facts/\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645.md",
	} {
		if c, err := Clean(p); err != nil || Ignored(c) {
			t.Errorf("%q should sync: %v", p, err)
		}
	}
}

func TestFoldAliasesCollide(t *testing.T) {
	t.Parallel()
	for a, b := range map[string]string{
		"context/plan.md": "context/plan\u200c.md",
		"facts/file.md":   "facts/f\u0131le.md",
		"facts/notes.md":  "facts/no\u00adtes.md",
		"facts/README.md": "facts/readme.md",
		"facts/café.md":   "facts/cafe\u200c\u0301.md",
		"facts/Café.md":   "facts/CAFE\u00ad\u0301.md",
		"facts/ŉ.md":      "facts/\u02bc\u200bn.md",
	} {
		if Fold(a) != Fold(b) {
			t.Errorf("Fold(%q) != Fold(%q)", a, b)
		}
	}
}
