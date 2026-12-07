package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func TestIgnoredPathsMatchServer(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	paths := []string{
		".obsidian/app.json", ".trash/x.md", ".shadowsync/state.json", ".claude/settings.json", "operators/alice/.codex/x",
		"operators/alice/notes/CLAUDE.md", "facts/AGENTS.md", ".mcp.json", "operators/alice/x/.agents/s.md", "GEMINI.md",
		"operators/alice/collected/not-synced/dump.bin", "operators/alice/collected/not-synced/README.md",
		"facts/.shadowsync/vault.json", "facts/hosts/.git/config", "operators/alice/x/.hg/hgrc", "facts/.gemini/x",
		"facts/assets/hosts/10.0.0.5.md", "operators/alice/status.md", "context/jira/x--alice.md", "README.md",
	}
	var checks []client.AccessCheck
	for _, p := range paths {
		checks = append(checks, client.AccessCheck{Path: p, Op: "write"})
	}
	res, err := ops["alice"].Access(context.Background(), "acme", checks)
	must(t, err)
	for i, p := range paths {
		if res[i].Ignored != pathnorm.Ignored(p) {
			t.Errorf("%s: server ignored=%v, CLI ignored=%v", p, res[i].Ignored, pathnorm.Ignored(p))
		}
	}
}

func cleanCorpus(t *testing.T) []string {
	t.Helper()
	in := []string{

		"a/b", "../x", "a\x00", "shared/Note.md", "a/./b",

		"", "/etc/passwd", "a/../b", "a//b", "a/", "a\\b", "a\nb", "a\x7fb", "a/b.", "a/b ", " a/b",
		"C:/x", "~/x", "a/b/..", ".", "..", "./a", strings.Repeat("a", 255), strings.Repeat("a", 256),
		strings.Repeat("a/", 600) + "x", strings.Repeat("ab/", 341) + "c",
		"a\u202eb.md", "a\u2066b", "a\u200eb", "a\u0085b", "a\u009bb", "a\tb",

		"facts/Caf\u0065\u0301.md", "facts/Caf\u00e9.md", "facts/\u212bngstr\u00f6m.md", "facts/\ufb01le.md",
		"operators/alice/status.md", "facts/assets/hosts/10.0.0.5.md", ".obsidian/app.json", "facts/x/.git/config",
	}

	files, _ := filepath.Glob(filepath.Join("..", "..", "internal", "pathnorm", "testdata", "fuzz", "FuzzClean", "*"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		must(t, err)
		for _, line := range strings.Split(string(b), "\n") {
			if q, ok := strings.CutPrefix(strings.TrimSpace(line), "string("); ok {
				if s, err := strconv.Unquote(strings.TrimSuffix(q, ")")); err == nil {
					in = append(in, s)
				}
			}
		}
	}
	return in
}

func TestCleanMatchesServer(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	corpus := cleanCorpus(t)
	sent := make([]string, len(corpus))
	checks := make([]client.AccessCheck, len(corpus))
	for i, p := range corpus {
		b, err := json.Marshal(p)
		must(t, err)
		must(t, json.Unmarshal(b, &sent[i]))
		checks[i] = client.AccessCheck{Path: p, Op: "write"}
	}
	res, err := ops["alice"].Access(context.Background(), "acme", checks)
	must(t, err)
	for i, p := range sent {
		cleaned, cerr := pathnorm.Clean(p)
		r := res[i]
		switch {
		case cerr != nil:
			if r.Allow || r.Ignored || r.Reason != cerr.Error() {
				t.Errorf("Clean(%q): CLI refuses (%v), server says %+v", p, cerr, r)
			}
		case strings.HasPrefix(r.Reason, pathnorm.ErrInvalid.Error()):
			t.Errorf("Clean(%q) = %q in the CLI, server refuses it: %s", p, cleaned, r.Reason)
		case r.Ignored != pathnorm.Ignored(cleaned):
			t.Errorf("Clean(%q) = %q: server ignored=%v, CLI ignored=%v", p, cleaned, r.Ignored, pathnorm.Ignored(cleaned))
		}
	}

	nfd, _ := pathnorm.Clean("facts/Caf\u0065\u0301.md")
	nfc, _ := pathnorm.Clean("facts/Caf\u00e9.md")
	if nfd != nfc {
		t.Errorf("NFD %q and NFC %q clean differently", nfd, nfc)
	}
}

type failingAccess struct{ *client.Client }

func (failingAccess) Access(context.Context, string, []client.AccessCheck) ([]client.Access, error) {
	return nil, errors.New("access unavailable")
}

func TestSyncWithoutAccessAnswers(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a := openVault(t, ops["alice"], "acme")
	root := t.TempDir()
	s, err := vaultsync.Open(root, "acme", "bob", failingAccess{ops["bob"]}, ops["bob"].Credentials().Device)
	must(t, err)
	b := &vault{t: t, root: root, s: s}
	s.Log = func(f string, x ...any) { b.logs = append(b.logs, sprintf(f, x...)) }

	a.write("operators/alice/status.md", "alice's")
	a.write("facts/assets/hosts/10.0.0.5.md", "# 10.0.0.5\n")
	a.cycle()
	b.cycle()

	_ = os.Chmod(b.path("operators/alice/status.md"), 0o644)
	b.write("operators/alice/status.md", "bob was here")
	b.cycle()
	b.wantFile("operators/alice/status.md", "alice's")

	_ = os.Chmod(b.path("facts/assets/hosts/10.0.0.5.md"), 0o644)
	b.write("facts/assets/hosts/10.0.0.5.md", "# 10.0.0.5\nos: linux\n")
	b.cycle()
	a.cycle()
	a.wantFile("facts/assets/hosts/10.0.0.5.md", "# 10.0.0.5\nos: linux\n")
}
