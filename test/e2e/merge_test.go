package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

const hostKey = "facts/assets/hosts/10.0.0.5.md"

var hostBase = strings.Join([]string{"# 10.0.0.5", "os: ?", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "nothing yet", ""}, "\n")

func hostWith(os, notes string) string {
	return strings.Join([]string{"# 10.0.0.5", "os: " + os, "", "## Ports", "22 ssh", "80 http", "", "## Notes", notes, ""}, "\n")
}

type blindRemote struct {
	*client.Client
	blind bool
}

func (b *blindRemote) Changes(ctx context.Context, eng string, since int64, limit int) (client.ChangesPage, error) {
	if b.blind {
		return client.ChangesPage{Next: since}, nil
	}
	return b.Client.Changes(ctx, eng, since, limit)
}

func mergeSetup(t *testing.T) (*Harness, *vault, *vault, *blindRemote) {
	t.Helper()
	h := Start(t, Options{})
	lead, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	br := &blindRemote{Client: lead}
	root := t.TempDir()
	s, err := vaultsync.Open(root, "acme", lead.Credentials().Operator, br, lead.Credentials().Device)
	must(t, err)
	l := &vault{t: t, root: root, s: s}
	s.Log = func(f string, x ...any) { l.logs = append(l.logs, sprintf(f, x...)) }
	a.write(hostKey, hostBase)
	a.cycle()
	l.cycle()
	l.wantFile(hostKey, hostBase)
	return h, a, l, br
}

func wantServer(t *testing.T, c *client.Client, key, want string) {
	t.Helper()
	f, err := c.Get(ctx, "acme", key)
	must(t, err)
	if string(f.Data) != want {
		t.Fatalf("server %s = %q, want %q", key, f.Data, want)
	}
}

func wantQuiet(t *testing.T, vs ...*vault) {
	t.Helper()
	for _, v := range vs {
		if r := v.cycle(); r != (vaultsync.Report{}) {
			t.Fatalf("expected a quiet cycle, got %+v (logs %v)", r, v.logs)
		}
	}
}

func TestSyncMergesTeammateEditsOnPull(t *testing.T) {
	t.Parallel()
	_, a, l, br := mergeSetup(t)
	a.write(hostKey, hostWith("linux", "nothing yet"))
	l.write(hostKey, hostWith("?", "creds reused from web01"))
	a.cycle()
	r := l.cycle()
	want := hostWith("linux", "creds reused from web01")
	if r.Merged != 1 || r.Conflicts != 0 || r.Pushed != 1 {
		t.Fatalf("report %+v logs %v", r, l.logs)
	}
	l.wantFile(hostKey, want)
	wantServer(t, br.Client, hostKey, want)
	a.cycle()
	a.wantFile(hostKey, want)
	if len(a.conflicts("facts/hosts"))+len(l.conflicts("facts/assets/hosts")) != 0 {
		t.Fatal("conflict copies made for a clean merge")
	}
	wantQuiet(t, a, l)
}

func TestSyncMergesTeammateEditsOnPush(t *testing.T) {
	t.Parallel()
	_, a, l, br := mergeSetup(t)
	a.write(hostKey, hostWith("linux", "nothing yet"))
	a.cycle()
	l.write(hostKey, hostWith("?", "creds reused from web01"))
	br.blind = true
	r := l.cycle()
	br.blind = false
	want := hostWith("linux", "creds reused from web01")
	if r.Merged != 1 || r.Conflicts != 0 || r.Pushed != 1 {
		t.Fatalf("report %+v logs %v", r, l.logs)
	}
	l.wantFile(hostKey, want)
	wantServer(t, br.Client, hostKey, want)
	a.cycle()
	a.wantFile(hostKey, want)
	wantQuiet(t, a, l)
}

func TestSyncOverlappingEditsKeepConflictCopy(t *testing.T) {
	t.Parallel()
	_, a, l, br := mergeSetup(t)
	a.write(hostKey, hostWith("linux", "nothing yet"))
	l.write(hostKey, hostWith("windows", "nothing yet"))
	a.cycle()
	r := l.cycle()
	if r.Merged != 0 || r.Conflicts != 1 {
		t.Fatalf("report %+v", r)
	}
	l.wantFile(hostKey, hostWith("linux", "nothing yet"))
	wantServer(t, br.Client, hostKey, hostWith("linux", "nothing yet"))
	cs := l.conflicts("facts/assets/hosts")
	if len(cs) != 1 {
		t.Fatalf("conflict copies %v", cs)
	}
	if b, _ := os.ReadFile(cs[0]); string(b) != hostWith("windows", "nothing yet") {
		t.Fatalf("conflict copy %q", b)
	}
}

func TestSyncMergeNeedsBase(t *testing.T) {
	t.Parallel()
	_, a, l, _ := mergeSetup(t)
	baseDir := filepath.Join(l.root, vaultsync.StateDir, "base")
	ents, _ := os.ReadDir(baseDir)
	if len(ents) != 1 {
		t.Fatalf("expected one base copy, got %d", len(ents))
	}

	must(t, os.WriteFile(filepath.Join(baseDir, ents[0].Name()), []byte("tampered"), 0o600))
	a.write(hostKey, hostWith("linux", "nothing yet"))
	l.write(hostKey, hostWith("?", "creds"))
	a.cycle()
	if r := l.cycle(); r.Merged != 0 || r.Conflicts != 1 {
		t.Fatalf("report %+v", r)
	}
}

func TestSyncBackfillsAndPrunesBases(t *testing.T) {
	t.Parallel()
	_, a, l, br := mergeSetup(t)
	baseDir := filepath.Join(l.root, vaultsync.StateDir, "base")
	must(t, os.RemoveAll(baseDir))
	must(t, os.MkdirAll(baseDir, 0o700))
	must(t, os.WriteFile(filepath.Join(baseDir, strings.Repeat("ab", 32)), []byte("old"), 0o600))
	s, err := vaultsync.Open(l.root, "acme", br.Credentials().Operator, br, br.Credentials().Device)
	must(t, err)
	l.s = s
	s.Log = func(f string, x ...any) { l.logs = append(l.logs, sprintf(f, x...)) }
	l.cycle()
	ents, _ := os.ReadDir(baseDir)
	if len(ents) != 1 || ents[0].Name() == strings.Repeat("ab", 32) {
		t.Fatalf("bases after backfill: %v", ents)
	}
	a.write(hostKey, hostWith("linux", "nothing yet"))
	l.write(hostKey, hostWith("?", "creds"))
	a.cycle()
	if r := l.cycle(); r.Merged != 1 {
		t.Fatalf("report %+v logs %v", r, l.logs)
	}

	a.cycle()
	l.cycle()
	if ents, _ := os.ReadDir(baseDir); len(ents) != 1 {
		t.Fatalf("stale bases kept: %d", len(ents))
	}
}

func TestSyncDoesNotMergeNonText(t *testing.T) {
	t.Parallel()
	_, a, l, _ := mergeSetup(t)
	key := "facts/assets/hosts/10.0.0.5.json"
	a.write(key, "{\n\"a\": 1,\n\"b\": 2,\n\"c\": 3\n}\n")
	a.cycle()
	l.cycle()
	a.write(key, "{\n\"a\": 9,\n\"b\": 2,\n\"c\": 3\n}\n")
	l.write(key, "{\n\"a\": 1,\n\"b\": 2,\n\"c\": 8\n}\n")
	a.cycle()
	if r := l.cycle(); r.Merged != 0 || r.Conflicts != 1 {
		t.Fatalf("report %+v", r)
	}
}
