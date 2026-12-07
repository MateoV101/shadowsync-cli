package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func serverPaths(t *testing.T, c *client.Client) []string {
	t.Helper()
	snap, err := c.Snapshot(ctx, "acme")
	must(t, err)
	var out []string
	for _, f := range snap.Files {
		out = append(out, f.Path)
	}
	return out
}

func TestSyncThroughSymlinkedRootDeletesNothing(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a := openVault(t, ops["alice"], "acme")
	a.write("operators/alice/a.md", "A")
	a.write("facts/x.md", "X")
	a.cycle()
	before := serverPaths(t, ops["alice"])
	link := filepath.Join(t.TempDir(), "acme-link")
	must(t, os.Symlink(a.root, link))
	s, err := vaultsync.Open(link, "acme", "alice", ops["alice"], ops["alice"].Credentials().Device)
	must(t, err)
	var logs []string
	s.Log = func(f string, x ...any) { logs = append(logs, sprintf(f, x...)) }
	r, err := s.Cycle(ctx)
	if err != nil || r.Deleted != 0 {
		t.Fatalf("cycle through a symlinked root: %+v, %v (logs %v)", r, err, logs)
	}
	if after := serverPaths(t, ops["alice"]); len(after) != len(before) {
		t.Fatalf("server files %v -> %v (logs %v)", before, after, logs)
	}
	a.wantFile("operators/alice/a.md", "A")
}

func TestCLISyncThroughSymlinkedRootDeletesNothing(t *testing.T) {
	t.Parallel()
	h, alice, _, aRoot, _ := twoOperators(t)
	must(t, os.MkdirAll(filepath.Join(aRoot, "operators", "alice"), 0o755))
	must(t, os.WriteFile(filepath.Join(aRoot, "operators", "alice", "note.md"), []byte("hello"), 0o644))
	alice.ok(aRoot, nil, "sync", "--now")
	c := h.LoginCode(h.CreateEnrollCode(t, "lead"))
	before := serverPaths(t, c)
	if len(before) == 0 {
		t.Fatal("nothing synced")
	}
	link := filepath.Join(alice.home, "acme-link")
	must(t, os.Symlink(aRoot, link))
	out, err := alice.run(link, []string{"PWD=" + link}, "sync", "--now")
	if after := serverPaths(t, c); len(after) != len(before) || err != nil {
		t.Fatalf("sync from inside a symlinked root: %d -> %d files, %v\n%s", len(before), len(after), err, out)
	}
	out, err = alice.run(aRoot, nil, "sync", "--vault", link, "--now")
	if after := serverPaths(t, c); len(after) != len(before) || err != nil {
		t.Fatalf("sync --vault <symlink>: %d -> %d files, %v\n%s", len(before), len(after), err, out)
	}
}

func TestSyncSymlinkedFolderIsNotDeleted(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	a.write("operators/alice/collected/a.md", "A")
	a.write("operators/alice/collected/b.md", "B")
	a.cycle()
	outside := filepath.Join(t.TempDir(), "moved")
	must(t, os.Rename(a.path("operators/alice/collected"), outside))
	must(t, os.Symlink(outside, a.path("operators/alice/collected")))
	r := a.cycle()
	if got := serverPaths(t, ops["alice"]); len(got) != 2 || r.Deleted != 0 {
		t.Fatalf("server has %v after the folder moved behind a symlink (%+v, logs %v)", got, r, a.logs)
	}
	if !containsLog(a.logs, "symlink") {
		t.Fatalf("no log about the symlinked folder: %v", a.logs)
	}
}

func TestSyncCaseOnlyRename(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a := openVault(t, ops["alice"], "acme")
	a.write("operators/alice/Report.md", "important findings")
	a.write("operators/alice/Loot/one.md", "one")
	a.write("operators/alice/Loot/two.md", "two")
	a.cycle()
	b := openVault(t, ops["bob"], "acme")
	b.cycle()
	b.wantFile("operators/alice/Report.md", "important findings")

	must(t, os.Rename(a.path("operators/alice/Report.md"), a.path("operators/alice/tmpname.md")))
	must(t, os.Rename(a.path("operators/alice/tmpname.md"), a.path("operators/alice/report.md")))
	must(t, os.Rename(a.path("operators/alice/Loot"), a.path("operators/alice/tmpdir")))
	must(t, os.Rename(a.path("operators/alice/tmpdir"), a.path("operators/alice/loot")))
	a.cycle()
	a.cycle()

	want := map[string]bool{"operators/alice/report.md": true, "operators/alice/loot/one.md": true, "operators/alice/loot/two.md": true}
	got := serverPaths(t, ops["alice"])
	if len(got) != len(want) {
		t.Fatalf("server has %v, want %v (logs %v)", got, want, a.logs)
	}
	for _, p := range got {
		if !want[p] {
			t.Fatalf("server has %v, want %v (logs %v)", got, want, a.logs)
		}
	}
	if rej := a.rejected(); len(rej) != 0 {
		t.Fatalf("rename quarantined %v (logs %v)", rej, a.logs)
	}
	a.wantFile("operators/alice/report.md", "important findings")

	b.cycle()
	b.cycle()
	b.wantFile("operators/alice/report.md", "important findings")
	b.wantFile("operators/alice/loot/one.md", "one")
	if !caseInsensitiveFS(t) {
		b.wantMissing("operators/alice/Report.md")
	}

	c := openVault(t, h.NewDevice(ops["bob"]), "acme")
	c.cycle()
	c.wantFile("operators/alice/report.md", "important findings")
}

func TestSyncLocalFolderInTheWayIsSkipped(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	b := openVault(t, ops["bob"], "acme")
	b.cycle()
	must(t, os.MkdirAll(b.path("operators/alice/thing.md/sub"), 0o755))
	must(t, os.WriteFile(b.path("operators/alice/thing.md/sub/n.txt"), []byte("x"), 0o644))
	_, err := ops["alice"].Put(ctx, "acme", "operators/alice/thing.md", []byte("teammate"), client.PutOptions{})
	must(t, err)
	_, err = ops["alice"].Put(ctx, "acme", "operators/alice/later.md", []byte("later"), client.PutOptions{})
	must(t, err)
	if _, err := b.s.Cycle(ctx); err != nil {
		t.Fatalf("cycle 1: %v", err)
	}
	if _, err := b.s.Cycle(ctx); err != nil {
		t.Fatalf("cycle 2: %v", err)
	}
	b.wantFile("operators/alice/later.md", "later")
	if !containsLog(b.logs, "operators/alice/thing.md") {
		t.Fatalf("blocked key not logged: %v", b.logs)
	}
	must(t, os.RemoveAll(b.path("operators/alice/thing.md")))
	b.cycle()
	b.wantFile("operators/alice/thing.md", "teammate")
}

type swapRemote struct {
	vaultsync.Remote
	done atomic.Bool
	swap func()
}

func (s *swapRemote) Access(ctx context.Context, eng string, checks []client.AccessCheck) ([]client.Access, error) {
	if s.done.CompareAndSwap(false, true) {
		s.swap()
	}
	return s.Remote.Access(ctx, eng, checks)
}

func TestSyncUploadReadStaysInVault(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "bob")
	b := openVault(t, ops["bob"], "acme")
	const k = "operators/bob/notes/a.md"
	b.write(k, "vault version 1")
	b.cycle()
	b.cycle()
	b.write(k, "vault version 2")
	fi, err := os.Lstat(b.path(k))
	must(t, err)
	outside := t.TempDir()
	secret := strings.Repeat("S", int(fi.Size()))
	must(t, os.WriteFile(filepath.Join(outside, "a.md"), []byte(secret), 0o644))
	must(t, os.Chtimes(filepath.Join(outside, "a.md"), fi.ModTime(), fi.ModTime()))
	b.s.Remote = &swapRemote{Remote: ops["bob"], swap: func() {
		must(t, os.Rename(b.path("operators/bob/notes"), b.path("operators/bob/notes-real")))
		must(t, os.Symlink(outside, b.path("operators/bob/notes")))
	}}
	_, _ = b.s.Cycle(ctx)
	f, err := ops["bob"].Get(ctx, "acme", k)
	must(t, err)
	if string(f.Data) == secret {
		t.Fatalf("uploaded a file from outside the vault (logs %v)", b.logs)
	}
}

func TestSyncSymlinkRaceWritesNothingOutside(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	for i := range 150 {
		_, err := ops["alice"].Put(ctx, "acme", fmt.Sprintf("operators/alice/assets/f%03d.md", i), []byte("teammate payload"), client.PutOptions{})
		must(t, err)
	}
	b := openVault(t, ops["bob"], "acme")
	outside := t.TempDir()
	dir := b.path("operators/alice/assets")
	real := b.path("operators/alice/assets-real")
	must(t, os.MkdirAll(real, 0o755))
	var stop atomic.Bool
	done := make(chan int)
	go func() {
		n := 0
		for !stop.Load() {
			_ = os.Remove(dir)
			_ = os.Rename(real, dir)
			_ = os.Rename(dir, real)
			_ = os.Symlink(outside, dir)
			n++
		}
		done <- n
	}()
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; i < 5 && time.Now().Before(deadline); i++ {
		_, _ = b.s.Cycle(ctx)
	}
	stop.Store(true)
	<-done
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("%d files written outside the vault", len(ents))
	}
}

type refuseOnce struct {
	vaultsync.Remote
	key  string
	done atomic.Bool
}

func (r *refuseOnce) Put(ctx context.Context, eng, p string, data []byte, o client.PutOptions) (client.PutResult, error) {
	if p == r.key && r.done.CompareAndSwap(false, true) {
		return client.PutResult{}, &client.APIError{Status: 409, Message: "path collides case-insensitively with an existing file"}
	}
	return r.Remote.Put(ctx, eng, p, data, o)
}

func TestSyncCaseRenameRefusedUploadKeepsTheFile(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	a.write("operators/alice/Report.md", "only copy")
	a.cycle()
	must(t, os.Rename(a.path("operators/alice/Report.md"), a.path("operators/alice/tmpname.md")))
	must(t, os.Rename(a.path("operators/alice/tmpname.md"), a.path("operators/alice/report.md")))
	a.s.Remote = &refuseOnce{Remote: ops["alice"], key: "operators/alice/report.md"}
	a.cycle()
	if rej := a.rejected(); len(rej) != 0 {
		t.Fatalf("refused rename target was quarantined: %v (logs %v)", rej, a.logs)
	}
	a.wantFile("operators/alice/report.md", "only copy")
	a.cycle()
	if got := serverPaths(t, ops["alice"]); len(got) != 1 || got[0] != "operators/alice/report.md" {
		t.Fatalf("server has %v (logs %v)", got, a.logs)
	}
}

func TestSyncCaseRenameAfterCompactionResync(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write("operators/alice/Report.md", "findings")
	a.cycle()
	b.cycle()
	b.wantFile("operators/alice/Report.md", "findings")
	must(t, os.Rename(a.path("operators/alice/Report.md"), a.path("operators/alice/tmpname.md")))
	must(t, os.Rename(a.path("operators/alice/tmpname.md"), a.path("operators/alice/report.md")))
	a.cycle()
	head, _ := h.Head(ctx)
	must(t, h.Compact(ctx, "acme", head))
	b.cycle()
	b.cycle()
	b.wantFile("operators/alice/report.md", "findings")
	if !caseInsensitiveFS(t) {
		b.wantMissing("operators/alice/Report.md")
	}
	if got := serverPaths(t, ops["alice"]); len(got) != 1 || got[0] != "operators/alice/report.md" {
		t.Fatalf("server has %v (bob's logs %v)", got, b.logs)
	}
	ents, err := os.ReadDir(b.path("operators/alice"))
	must(t, err)
	for _, e := range ents {
		if e.Name() == "Report.md" {
			t.Fatalf("bob's copy kept the old name (logs %v)", b.logs)
		}
	}
}
