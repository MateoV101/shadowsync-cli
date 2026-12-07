package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

type vault struct {
	t    *testing.T
	root string
	s    *vaultsync.Syncer
	logs []string
}

func openVault(t *testing.T, c *client.Client, eng string) *vault {
	t.Helper()
	root := t.TempDir()
	s, err := vaultsync.Open(root, eng, c.Credentials().Operator, c, c.Credentials().Device)
	must(t, err)
	v := &vault{t: t, root: root, s: s}
	s.Log = func(f string, a ...any) { v.logs = append(v.logs, sprintf(f, a...)) }
	return v
}

func sprintf(f string, a ...any) string { return strings.TrimSpace(fmtSprintf(f, a...)) }

func (v *vault) cycle() vaultsync.Report {
	v.t.Helper()
	r, err := v.s.Cycle(ctx)
	if err != nil {
		v.t.Fatalf("cycle: %v (logs: %v)", err, v.logs)
	}
	return r
}

func (v *vault) path(k string) string { return filepath.Join(v.root, filepath.FromSlash(k)) }

func (v *vault) write(k, data string) {
	v.t.Helper()
	p := v.path(k)
	must(v.t, os.MkdirAll(filepath.Dir(p), 0o755))
	_ = os.Chmod(p, 0o644)
	must(v.t, os.WriteFile(p, []byte(data), 0o644))

	future := time.Now().Add(time.Duration(len(v.logs)+1) * time.Millisecond * 7)
	_ = os.Chtimes(p, future, future)
}

func (v *vault) read(k string) (string, bool) {
	b, err := os.ReadFile(v.path(k))
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (v *vault) wantFile(k, data string) {
	v.t.Helper()
	got, ok := v.read(k)
	if !ok || got != data {
		v.t.Fatalf("%s = %q (exists %v), want %q; logs %v", k, got, ok, data, v.logs)
	}
}

func (v *vault) wantMissing(k string) {
	v.t.Helper()
	if _, ok := v.read(k); ok {
		v.t.Fatalf("%s should not exist; logs %v", k, v.logs)
	}
}

func (v *vault) rejected() []string {
	var out []string
	_ = filepath.Walk(filepath.Join(v.root, vaultsync.StateDir, "rejected"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (v *vault) conflicts(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(v.path(dir), "*.conflict-*"))
	return m
}

func TestSyncBasicAndReadOnlyTeammates(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.cycle()
	b.cycle()

	a.write("operators/alice/scans/nmap.md", "22/tcp open ssh")
	a.write("context/hosts/10.0.0.5/10.0.0.5--alice.md", "host")
	if r := a.cycle(); r.Pushed != 2 {
		t.Fatalf("pushed %d", r.Pushed)
	}
	if r := a.cycle(); r != (vaultsync.Report{}) {
		t.Fatalf("second cycle not idle: %+v", r)
	}
	b.cycle()
	b.wantFile("operators/alice/scans/nmap.md", "22/tcp open ssh")
	fi, _ := os.Stat(b.path("operators/alice/scans/nmap.md"))
	if fi.Mode().Perm()&0o222 != 0 {
		t.Fatalf("teammate file writable locally: %v", fi.Mode())
	}

	a.write("operators/alice/scans/nmap.md", "22/tcp open ssh\n80/tcp open http")
	a.cycle()
	b.cycle()
	b.wantFile("operators/alice/scans/nmap.md", "22/tcp open ssh\n80/tcp open http")
	must(t, os.Remove(a.path("operators/alice/scans/nmap.md")))
	a.cycle()
	b.cycle()
	b.wantMissing("operators/alice/scans/nmap.md")
}

func TestSyncRevertsForbiddenLocalChanges(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write("operators/alice/assets/plan.md", "alice plan")
	a.write("context/findings/sqli--alice.md", "sqli")
	a.cycle()
	b.cycle()

	b.write("operators/alice/assets/plan.md", "bob was here")
	b.write("operators/alice/assets/new.md", "sneaky")
	b.write("context/findings/sqli--alice.md", "tampered")
	r := b.cycle()
	if r.Reverted != 3 || r.Pushed != 0 {
		t.Fatalf("report %+v logs %v", r, b.logs)
	}
	b.wantFile("operators/alice/assets/plan.md", "alice plan")
	b.wantMissing("operators/alice/assets/new.md")
	b.wantFile("context/findings/sqli--alice.md", "sqli")
	if n := len(b.rejected()); n != 3 {
		t.Fatalf("quarantined %d files, want 3", n)
	}
	must(t, os.Remove(b.path("operators/alice/assets/plan.md")))
	b.cycle()
	b.wantFile("operators/alice/assets/plan.md", "alice plan")

	f, err := ops["alice"].Get(ctx, "acme", "operators/alice/assets/plan.md")
	must(t, err)
	if string(f.Data) != "alice plan" {
		t.Fatal("server modified")
	}
	if _, err := ops["alice"].Get(ctx, "acme", "operators/alice/assets/new.md"); client.StatusOf(err) != 404 {
		t.Fatal("bob's file reached alice's folder on the server")
	}
}

func TestSyncNewOperatorJoinsMidEngagement(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	lead, ops := h.Engagement("acme", "alice", "bob")
	_, err := lead.Put(ctx, "acme", "engagement/scope.md", []byte("10.0.0.0/24"), client.PutOptions{})
	must(t, err)
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	for i, n := range []string{"a", "b", "c"} {
		a.write("operators/alice/scans/"+n+".md", strings.Repeat("x", i+1))
	}
	b.write("operators/bob/status.md", "web enum")
	a.cycle()
	b.cycle()

	carol := h.AddMember(lead, "acme", "carol")
	c := openVault(t, carol, "acme")
	r := c.cycle()
	if r.Pulled != 5 {
		t.Fatalf("carol pulled %d, want 5 (logs %v)", r.Pulled, c.logs)
	}
	c.wantFile("engagement/scope.md", "10.0.0.0/24")
	c.wantFile("operators/bob/status.md", "web enum")
	c.write("operators/carol/status.md", "joined: AD")
	c.cycle()
	a.cycle()
	b.cycle()
	a.wantFile("operators/carol/status.md", "joined: AD")
	b.wantFile("operators/carol/status.md", "joined: AD")

	c.write("operators/alice/scans/a.md", "carol")
	if r := c.cycle(); r.Reverted != 1 {
		t.Fatalf("carol revert: %+v", r)
	}
}

func TestSyncSameOperatorTwoDevicesConflict(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	laptop := ops["alice"]
	kali := h.NewDevice(laptop)
	v1, v2 := openVault(t, laptop, "acme"), openVault(t, kali, "acme")
	v1.write("operators/alice/assets/n.md", "base")
	v1.cycle()
	v2.cycle()
	v1.write("operators/alice/assets/n.md", "from laptop")
	v2.write("operators/alice/assets/n.md", "from kali")
	v1.cycle()
	r := v2.cycle()
	if r.Conflicts != 1 {
		t.Fatalf("conflicts %+v logs %v", r, v2.logs)
	}
	v2.wantFile("operators/alice/assets/n.md", "from laptop")
	cs := v2.conflicts("operators/alice/assets")
	if len(cs) != 1 {
		t.Fatalf("conflict copies: %v", cs)
	}
	if b, _ := os.ReadFile(cs[0]); string(b) != "from kali" {
		t.Fatalf("conflict copy = %q", b)
	}

	v2.cycle()
	v1.cycle()
	if len(v1.conflicts("operators/alice/assets")) != 1 {
		t.Fatal("conflict copy not synced to other device")
	}
}

func TestSyncConcurrentCreateSamePathOtherDevice(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	v1, v2 := openVault(t, ops["alice"], "acme"), openVault(t, h.NewDevice(ops["alice"]), "acme")
	v1.cycle()
	v2.cycle()
	v1.write("operators/alice/assets/todo.md", "one")
	v2.write("operators/alice/assets/todo.md", "two")
	v1.cycle()
	v2.cycle()
	v2.wantFile("operators/alice/assets/todo.md", "one")
	if len(v2.conflicts("operators/alice/assets")) != 1 {
		t.Fatal("create/create conflict lost data")
	}
}

func TestSyncAtomicSaveAndRapidEdits(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write("operators/alice/assets/n.md", "v0")
	a.cycle()

	tmp := a.path("operators/alice/assets/.n.md.swp")
	must(t, os.WriteFile(tmp, []byte("v1"), 0o644))
	a.cycle()
	must(t, os.Rename(tmp, a.path("operators/alice/assets/n.md")))
	for i := 2; i < 30; i++ {
		a.write("operators/alice/assets/n.md", "v"+itoa(int64(i)))
	}
	a.cycle()
	b.cycle()
	b.wantFile("operators/alice/assets/n.md", "v29")
	b.wantMissing("operators/alice/assets/.n.md.swp")
}

func TestSyncIgnoresLocalOnlyAndSymlinks(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write(".obsidian/app.json", `{"secret":"local"}`)
	a.write(".claude/settings.json", "{}")
	a.write("operators/alice/.DS_Store", "junk")
	must(t, os.MkdirAll(a.path("context"), 0o755))
	must(t, os.Symlink("/etc/hosts", a.path("context/hosts-link.md")))
	must(t, os.Symlink("/etc", a.path("operators/alice/etc")))
	r := a.cycle()
	if r.Pushed != 0 {
		t.Fatalf("pushed %d local-only/symlink files", r.Pushed)
	}
	b.cycle()
	b.wantMissing("context/hosts-link.md")
	b.wantMissing(".obsidian/app.json")
	snap, err := ops["bob"].Snapshot(ctx, "acme")
	must(t, err)
	if len(snap.Files) != 0 {
		t.Fatalf("server has %v", snap.Files)
	}
}

func TestSyncDoesNotWriteThroughSymlinkedDir(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	_, err := ops["alice"].Put(ctx, "acme", "operators/alice/assets/x.md", []byte("payload"), client.PutOptions{})
	must(t, err)
	b := openVault(t, ops["bob"], "acme")
	outside := t.TempDir()
	must(t, os.MkdirAll(b.path("operators/alice"), 0o755))
	must(t, os.Symlink(outside, b.path("operators/alice/assets")))
	_, _ = b.s.Cycle(ctx)
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("file written outside vault: %v", ents)
	}

	_, err = ops["alice"].Put(ctx, "acme", "operators/alice/assets/sub/deep/y.md", []byte("payload"), client.PutOptions{})
	must(t, err)
	_, _ = b.s.Cycle(ctx)
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("nested dirs created outside vault: %v", ents)
	}
}

func TestSyncDoesNotDeleteThroughSymlinkedDir(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	put, err := ops["alice"].Put(ctx, "acme", "operators/alice/notes/x.md", []byte("payload"), client.PutOptions{})
	must(t, err)
	b := openVault(t, ops["bob"], "acme")
	b.cycle()
	b.wantFile("operators/alice/notes/x.md", "payload")
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "x.md"), []byte("not the vault's"), 0o644))
	must(t, os.Chmod(b.path("operators/alice/notes/x.md"), 0o644))
	must(t, os.RemoveAll(b.path("operators/alice/notes")))
	must(t, os.Symlink(outside, b.path("operators/alice/notes")))
	must(t, ops["alice"].Delete(ctx, "acme", "operators/alice/notes/x.md", put.ETag))
	_, _ = b.s.Cycle(ctx)
	if got, err := os.ReadFile(filepath.Join(outside, "x.md")); err != nil || string(got) != "not the vault's" {
		t.Fatalf("remote delete reached a file outside the vault: %v %q", err, got)
	}
}

func TestSyncLongOfflineCompaction(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write("operators/alice/old.md", "old")
	b.write("operators/bob/mine.md", "v1")
	a.cycle()
	b.cycle()

	b.write("operators/bob/mine.md", "offline edit")
	a.write("operators/alice/new.md", "new")
	must(t, os.Remove(a.path("operators/alice/old.md")))
	a.cycle()
	head, _ := h.Head(ctx)
	must(t, h.Compact(ctx, "acme", head))
	b.cycle()
	b.wantFile("operators/alice/new.md", "new")
	b.wantMissing("operators/alice/old.md")
	b.wantFile("operators/bob/mine.md", "offline edit")
	f, err := ops["alice"].Get(ctx, "acme", "operators/bob/mine.md")
	must(t, err)
	if string(f.Data) != "offline edit" {
		t.Fatalf("server has %q", f.Data)
	}
	if !containsLog(b.logs, "resync") {
		t.Fatalf("no resync logged: %v", b.logs)
	}
}

func TestSyncRemoteDeleteVsLocalEdit(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	v1, v2 := openVault(t, ops["alice"], "acme"), openVault(t, h.NewDevice(ops["alice"]), "acme")
	v1.write("operators/alice/n.md", "base")
	v1.cycle()
	v2.cycle()
	must(t, os.Remove(v1.path("operators/alice/n.md")))
	v1.cycle()
	v2.write("operators/alice/n.md", "edited offline")
	v2.cycle()
	v2.wantFile("operators/alice/n.md", "edited offline")
	v1.cycle()
	v1.wantFile("operators/alice/n.md", "edited offline")
}

func TestSyncUnicodeAndCaseCollision(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.write("operators/alice/café.md", "nfd")
	a.cycle()
	if r := a.cycle(); r.Pushed != 0 {
		t.Fatalf("NFD file re-pushed: %+v", r)
	}
	b.cycle()
	b.wantFile("operators/alice/café.md", "nfd")

	a.write("context/hosts/Web01.md", "alice")
	a.cycle()
	b.cycle()
	b.write("context/hosts/WEB01-notes.md", "fine")
	b.write("context/Hosts/other.md", "collides")
	r := b.cycle()
	if _, err := ops["alice"].Get(ctx, "acme", "context/Hosts/other.md"); client.StatusOf(err) != 404 {
		t.Fatal("colliding folder reached server")
	}
	if caseInsensitiveFS(t) {

		f, err := ops["alice"].Get(ctx, "acme", "context/hosts/other.md")
		must(t, err)
		if string(f.Data) != "collides" {
			t.Fatalf("merged file = %q", f.Data)
		}
	} else if r.Reverted < 1 {
		t.Fatalf("case collision not handled: %+v logs %v", r, b.logs)
	}
}

func caseInsensitiveFS(t *testing.T) bool {
	t.Helper()
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "probe"), nil, 0o600)
	_, err := os.Stat(filepath.Join(d, "PROBE"))
	return err == nil
}

func TestSyncOversizeFileSkippedOnce(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{MaxFileSize: 1024})
	_, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	a.write("operators/alice/raw/huge.xml", strings.Repeat("x", 4096))
	if r := a.cycle(); r.Skipped != 1 {
		t.Fatalf("report %+v", r)
	}
	if r := a.cycle(); r.Skipped != 0 {
		t.Fatalf("oversize retried every cycle: %+v", r)
	}
	a.wantFile("operators/alice/raw/huge.xml", strings.Repeat("x", 4096))
	a.write("operators/alice/raw/huge.xml", "small now")
	if r := a.cycle(); r.Pushed != 1 {
		t.Fatalf("shrunk file not pushed: %+v", r)
	}
}

func TestSyncRoleChangeAndRemoval(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	lead, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	a.cycle()
	a.write("engagement/scope.md", "alice scope")
	if r := a.cycle(); r.Reverted != 1 {
		t.Fatalf("operator scope edit not reverted: %+v", r)
	}
	must(t, lead.SetMember(ctx, "acme", "alice", "lead"))
	a.write("engagement/scope.md", "alice scope")
	if r := a.cycle(); r.Pushed != 1 {
		t.Fatalf("promoted lead cannot write scope: %+v %v", r, a.logs)
	}
	_, err := lead.RemoveMember(ctx, "acme", "alice")
	must(t, err)
	if _, err := a.s.Cycle(ctx); err == nil {
		t.Fatal("removed member kept syncing")
	}
}

func TestSyncVaultBindingAndStateCorruption(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	must(t, h.Admin.CreateEngagement(ctx, "other"))
	a := openVault(t, ops["alice"], "acme")
	a.cycle()
	if _, err := vaultsync.Open(a.root, "other", "alice", ops["alice"], ""); err == nil {
		t.Fatal("vault reused for another engagement")
	}

	must(t, os.WriteFile(filepath.Join(a.root, vaultsync.StateDir, "state.json"), []byte("{garbage"), 0o600))
	if _, err := vaultsync.Open(a.root, "acme", "alice", ops["alice"], ""); err != nil {
		t.Fatalf("corrupt state with a backup: %v", err)
	}
}

func containsLog(logs []string, sub string) bool {
	for _, l := range logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func TestFactsSharedEditingAndNotSynced(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	page := "facts/assets/hosts/10.0.0.5.md"
	a.write(page, "# 10.0.0.5\nos: linux\n\n## Ports\n22 ssh\n")
	a.write("operators/alice/collected/not-synced/ntds.dit", "secret dump")
	a.cycle()
	b.cycle()
	b.wantMissing("operators/alice/collected/not-synced/ntds.dit")
	a.wantFile("operators/alice/collected/not-synced/ntds.dit", "secret dump")

	if fi, err := os.Stat(b.path(page)); err != nil || fi.Mode().Perm()&0o200 == 0 {
		t.Fatalf("facts page not writable for bob: %v", err)
	}
	b.write(page, "# 10.0.0.5\nos: linux\n\n## Ports\n22 ssh\n80 http\n")
	if r := b.cycle(); r.Pushed != 1 {
		t.Fatalf("bob's edit not pushed: %+v %v", r, b.logs)
	}
	a.cycle()
	a.wantFile(page, "# 10.0.0.5\nos: linux\n\n## Ports\n22 ssh\n80 http\n")

	must(t, os.Remove(b.path(page)))
	b.cycle()
	b.cycle()
	b.wantFile(page, "# 10.0.0.5\nos: linux\n\n## Ports\n22 ssh\n80 http\n")

	if _, err := ops["bob"].Get(context.Background(), "acme", page); err != nil {
		t.Fatalf("page gone from server: %v", err)
	}
}

func (v *vault) settleClock(key string) func(time.Duration) time.Time {
	v.t.Helper()
	fi, err := os.Stat(v.path(key))
	must(v.t, err)
	now := fi.ModTime()
	v.s.Now = func() time.Time { return now }
	return func(d time.Duration) time.Time { now = now.Add(d); return now }
}

func TestSyncSettleWaitsForQuietFile(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.s.Settle, a.s.MaxWait = 3*time.Second, 2*time.Minute
	const k = "operators/alice/assets/collector.json"
	a.write(k, `{"n":1}`)
	tick := a.settleClock(k)
	tick(time.Second)
	if r := a.cycle(); r.Pushed != 0 || r.Waiting != 1 {
		t.Fatalf("fresh file: %+v, want waiting 1, pushed 0", r)
	}
	tick(time.Second)
	if r := a.cycle(); r.Pushed != 0 || r.Waiting != 1 {
		t.Fatalf("still settling: %+v", r)
	}
	tick(2 * time.Second)
	if r := a.cycle(); r.Pushed != 1 || r.Waiting != 0 {
		t.Fatalf("settled file: %+v, want pushed 1", r)
	}
	if r := a.cycle(); r != (vaultsync.Report{}) {
		t.Fatalf("not idle after push: %+v", r)
	}
	b.cycle()
	b.wantFile(k, `{"n":1}`)

	const big = "operators/alice/assets/big.json"
	a.write(big, strings.Repeat("x", 2<<20))
	tick = a.settleClock(big)
	tick(5 * time.Second)
	if r := a.cycle(); r.Pushed != 0 || r.Waiting != 1 {
		t.Fatalf("2 MB file after 5s: %+v, want waiting", r)
	}
	tick(6 * time.Second)
	if r := a.cycle(); r.Pushed != 1 {
		t.Fatalf("2 MB file after 11s: %+v, want pushed", r)
	}
}

func TestSyncSettleMaxWait(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	a.s.Settle, a.s.MaxWait = 3*time.Second, 2*time.Minute
	const k = "operators/alice/assets/collector.json"
	a.write(k, "v0")
	tick := a.settleClock(k)

	pushedAt := -1
	for i := 1; i <= 70; i++ {
		now := tick(2 * time.Second)
		a.write(k, "v"+itoa(int64(i)))
		must(t, os.Chtimes(a.path(k), now, now))
		tick(time.Second)
		r := a.cycle()
		if r.Pushed > 0 {
			pushedAt = i
			break
		}
		if r.Waiting != 1 {
			t.Fatalf("rewrite %d: %+v, want waiting 1", i, r)
		}
	}

	if pushedAt != 41 {
		t.Fatalf("pushed at rewrite %d, want 41", pushedAt)
	}
	b.cycle()
	b.wantFile(k, "v"+itoa(int64(pushedAt)))
}

func TestSyncSkipsFileChangedWhileRead(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	const k = "operators/alice/assets/n.md"
	a.write(k, "first")
	a.s.AfterRead = func(key string) {
		if key == k {
			a.s.AfterRead = nil
			a.write(k, "second, longer")
		}
	}
	if r := a.cycle(); r.Pushed != 0 {
		t.Fatalf("file changed during read was pushed: %+v", r)
	}
	snap, err := ops["bob"].Snapshot(ctx, "acme")
	must(t, err)
	if len(snap.Files) != 0 {
		t.Fatalf("server has %v", snap.Files)
	}
	if r := a.cycle(); r.Pushed != 1 {
		t.Fatalf("next cycle: %+v, want pushed 1", r)
	}
	b.cycle()
	b.wantFile(k, "second, longer")
}

func TestSyncProgress(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice", "bob")
	a, b := openVault(t, ops["alice"], "acme"), openVault(t, ops["bob"], "acme")
	type ev struct {
		phase       string
		done, total int
	}
	var got []ev
	record := func(phase string, done, total int) { got = append(got, ev{phase, done, total}) }
	a.cycle()
	b.cycle()
	a.s.Progress, b.s.Progress = record, record

	const n = 5
	for i := range n {
		a.write(fmtSprintf("operators/alice/notes/%d.md", i), fmtSprintf("note %d", i))
	}
	got = nil
	a.cycle()
	if len(got) == 0 || got[len(got)-1] != (ev{"upload", n, n}) {
		t.Fatalf("upload progress = %v, want it to end at upload %d/%d", got, n, n)
	}
	for i, e := range got {
		if e.phase != "upload" || e.done < 1 || e.done > e.total || (i > 0 && e.done < got[i-1].done) {
			t.Fatalf("upload progress = %v", got)
		}
	}

	got = nil
	b.cycle()
	if len(got) == 0 || got[len(got)-1].phase != "download" || got[len(got)-1].done != got[len(got)-1].total {
		t.Fatalf("download progress = %v, want a download phase that completes", got)
	}

	got = nil
	a.cycle()
	b.cycle()
	if len(got) != 0 {
		t.Fatalf("quiet cycles reported progress: %v", got)
	}
}
