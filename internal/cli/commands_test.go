package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/team"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func TestCommandTable(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range commands {
		for _, n := range append([]string{c.name}, c.aliases...) {
			if seen[n] {
				t.Errorf("%q is defined twice", n)
			}
			seen[n] = true
		}
		if c.run == nil {
			t.Errorf("%s has no run", c.name)
		}
	}
	for name, want := range map[string]string{
		"shell": "terminal", "-h": "help", "--help": "help", "--version": "--version", "version": "version", "update": "update",
		"claude": "claude", "codex": "codex", "team": "team",
	} {
		if c, ok := lookup(name); !ok || c.name != want {
			t.Errorf("lookup(%q) = %q, %v; want %q", name, c.name, ok, want)
		}
	}
	if _, ok := lookup("nope"); ok {
		t.Error("unknown command found")
	}

	for name, want := range map[string]bool{"claude": true, "codex": true, "terminal": true, "shell": true, "sync": false, "team": false, "nope": false} {
		if sessionCommand(name) != want {
			t.Errorf("sessionCommand(%q) != %v", name, want)
		}
	}
	for name, want := range map[string]bool{"claude": true, "codex": true, "terminal": false, "ss": false} {
		if agentBinary(name) != want {
			t.Errorf("agentBinary(%q) != %v", name, want)
		}
	}

	for _, c := range commands {
		own := c.name == "claude" || c.name == "codex" || c.name == "hook" || c.name == "mcp"
		if c.ownHelp != own {
			t.Errorf("%s: ownHelp = %v", c.name, c.ownHelp)
		}
	}
}

func TestDispatchUnknown(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"nope", "init", "invite"} {
		var ee *exitError
		if err := dispatch(ctx, name, nil); !errors.As(err, &ee) || ee.code != 2 {
			t.Fatalf("unknown command %s: %v", name, err)
		}
	}
	if exitCode(&exitError{code: 7}) != 7 || exitCode(errors.New("x")) != 1 || exitCode(nil) != 0 {
		t.Fatal("exit codes")
	}
}

func TestResolveVersion(t *testing.T) {
	if resolveVersion("v1.2.3") != "v1.2.3" {
		t.Fatal("ldflags version ignored")
	}

	if v := resolveVersion("dev"); v != "dev" {
		t.Logf("build info version %q", v)
	}
}

func TestVaultCheckCommand(t *testing.T) {
	plainOutput(t)
	t.Setenv("SS_VAULT", "")
	root := t.TempDir()
	if err := vault.WriteConfig(root, vault.Config{Engagement: "acme", Operator: "alice"}); err != nil {
		t.Fatal(err)
	}
	put := func(p, s string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("facts/findings/ok.md", "---\ntype: finding\nowner: alice\ncreated: 2026-11-18T10:00:00Z\nseverity: low\nstate: wip\nevidence: \"[[operators/alice/collected/raw/x/20261118T100000Z-h.txt]]\"\n---\n# ok\n")
	put("operators/alice/collected/raw/x/20261118T100000Z-h.txt", "x")
	run := func(args ...string) (string, int) {
		var err error
		out := captureStdout(t, func() { err = dispatch(context.Background(), "vault", args) })
		return out, exitCode(err)
	}
	if out, code := run("check", "--vault", root); code != 0 || out != "1 notes checked: no problems.\n" {
		t.Fatalf("clean: %d %q", code, out)
	}
	put("facts/findings/bad.md", "---\ntype: finding\nowner: alice\n---\n# bad\nsee [[nowhere]]\n")
	out, code := run("check", "--vault", root)
	want := "Missing frontmatter (1)\n  facts/findings/bad.md: finding without created, severity, state\n\n" +
		"Findings and credentials with no evidence (1)\n  facts/findings/bad.md: finding with no evidence property\n\n" +
		"Dangling wikilinks (1)\n  facts/findings/bad.md: [[nowhere]] doesn't resolve\n\n2 notes checked: 3 problems.\n"
	if code != 1 || out != want {
		t.Fatalf("problems: %d\n%s\nwant\n%s", code, out, want)
	}
	t.Chdir(filepath.Join(root, "facts"))
	out, code = run("check", "--json")
	var rep team.CheckReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code != 1 || rep.Notes != 2 || len(rep.Issues) != 3 || rep.Issues[2].Kind != "link" {
		t.Fatalf("--json: %d %v %s", code, err, out)
	}
	for _, args := range [][]string{{}, {"fix"}, {"check", "x"}, {"check", "--nope"}} {
		if _, code := run(args...); code != 2 {
			t.Errorf("ss vault %v: exit %d, want 2", args, code)
		}
	}
	t.Chdir(t.TempDir())
	if _, code := run("check"); code != 1 {
		t.Errorf("outside a vault: exit %d", code)
	}
}

func TestMCPWriteToolsNeedWriterRole(t *testing.T) {
	plainOutput(t)
	home := t.TempDir()
	t.Setenv("SS_HOME", home)
	t.Setenv("SS_VAULT", "")
	root := t.TempDir()
	if err := vault.WriteConfig(root, vault.Config{Engagement: "acme", Operator: "alice"}); err != nil {
		t.Fatal(err)
	}
	tools := func() string {
		t.Helper()
		in, err := os.CreateTemp(t.TempDir(), "in")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = in.WriteString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
		_, _ = in.Seek(0, 0)
		old := os.Stdin
		os.Stdin = in
		defer func() { os.Stdin = old; in.Close() }()
		return captureStdout(t, func() {
			if err := dispatch(context.Background(), "mcp", []string{"--vault", root}); err != nil {
				t.Error(err)
			}
		})
	}
	for role, want := range map[string]bool{"": false, "viewer": false, "guest": false, "operator": true, "lead": true, "owner": true} {
		_ = os.Remove(filepath.Join(root, ".shadowsync", "role"))
		vault.SaveRole(root, role)
		if got := strings.Contains(tools(), `"vault_write"`); got != want {
			t.Errorf("role %q: write tools offered = %v", role, got)
		}
	}
	out := captureStdout(t, func() {
		if err := dispatch(context.Background(), "bridge-dir", []string{"--vault", root}); err != nil {
			t.Error(err)
		}
	})
	want, _ := team.BridgeDir(root)
	if dir := strings.TrimSpace(out); dir != want || !strings.HasPrefix(dir, filepath.Join(home, "bridge")+string(filepath.Separator)) || len(filepath.Base(dir)) != 16 {
		t.Fatalf("bridge-dir: %q, want %q under %s", out, want, home)
	}
}
