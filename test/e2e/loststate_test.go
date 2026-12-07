package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func lostStateWorld(t *testing.T, lose func(root string), compact ...bool) (a, b *vault, k func(string) string) {
	t.Helper()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	alice := ops["alice"]
	a = openVault(t, alice, "acme")
	b = openVault(t, h.NewDevice(alice), "acme")
	k = func(n string) string { return "operators/alice/assets/" + n }
	a.write(k("keep.md"), "same\n")
	a.write(k("gone.md"), "will be deleted remotely\n")
	a.write(k("both.md"), "base\n")
	a.write(k("old.md"), "edited remotely later\n")
	a.write(k("scan.bin"), "\x00binary v1")
	a.cycle()
	b.cycle()

	b.must(os.Remove(b.path(k("gone.md"))))
	b.write(k("both.md"), "b's version\n")
	b.write(k("old.md"), "newer from b\n")
	b.write(k("scan.bin"), "\x00binary v2")
	b.cycle()
	a.write(k("both.md"), "a's version\n")
	a.write(k("mine.md"), "only on a\n")
	if len(compact) > 0 && compact[0] {

		head, err := h.Head(ctx)
		must(t, err)
		must(t, h.Compact(ctx, "acme", head))
	}

	lose(a.root)
	s, err := vaultsync.Open(a.root, "acme", alice.Credentials().Operator, alice, alice.Credentials().Device)
	must(t, err)
	a.s = s
	s.Log = func(f string, x ...any) { a.logs = append(a.logs, sprintf(f, x...)) }
	return a, b, k
}

func TestSyncLostStateKeepsRemoteChanges(t *testing.T) {
	t.Parallel()
	for _, compacted := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh-log", true: "compacted-log"}[compacted], func(t *testing.T) {
			lostStateCase(t, compacted)
		})
	}
}

func lostStateCase(t *testing.T, compacted bool) {
	t.Helper()
	a, b, k := lostStateWorld(t, func(root string) {
		for _, f := range []string{"state.json", "state.json.bak"} {
			_ = os.Remove(filepath.Join(root, vaultsync.StateDir, f))
		}
	}, compacted)
	r := a.cycle()
	if !containsLog(a.logs, "sync state was missing") {
		t.Fatalf("no notice: %v", a.logs)
	}
	b.cycle()
	for _, v := range []*vault{a, b} {
		v.wantMissing(k("gone.md"))
		v.wantFile(k("old.md"), "newer from b\n")
		v.wantFile(k("scan.bin"), "\x00binary v2")
		v.wantFile(k("keep.md"), "same\n")
		v.wantFile(k("mine.md"), "only on a\n")
	}

	cs := a.conflicts("operators/alice/assets")
	if len(cs) != 1 || !strings.Contains(cs[0], "both.conflict-") || r.Conflicts != 1 {
		t.Fatalf("conflict copies %v, report %+v, logs %v", cs, r, a.logs)
	}
	if got, _ := os.ReadFile(cs[0]); string(got) != "a's version\n" {
		t.Fatalf("conflict copy holds %q", got)
	}

	if r := a.cycle(); r.Pushed+r.Pulled+r.Deleted+r.Conflicts != 0 {
		t.Fatalf("second cycle not quiet: %+v", r)
	}
}

func TestSyncCorruptStateRecoversFromBackup(t *testing.T) {
	t.Parallel()
	a, b, k := lostStateWorld(t, func(root string) {
		must(t, os.WriteFile(filepath.Join(root, vaultsync.StateDir, "state.json"), []byte("{garbage"), 0o600))
	})
	r := a.cycle()
	if !containsLog(a.logs, "recovered it from the backup") {
		t.Fatalf("no recovery notice: %v", a.logs)
	}
	b.cycle()
	for _, v := range []*vault{a, b} {
		v.wantMissing(k("gone.md"))
		v.wantFile(k("old.md"), "newer from b\n")
		v.wantFile(k("mine.md"), "only on a\n")
	}
	if cs := a.conflicts("operators/alice/assets"); len(cs) != 1 || r.Conflicts != 1 {
		t.Fatalf("conflicts %v %+v", cs, r)
	}
}

func TestSyncCorruptStateWithoutBackupStartsOver(t *testing.T) {
	t.Parallel()
	a, _, k := lostStateWorld(t, func(root string) {
		must(t, os.WriteFile(filepath.Join(root, vaultsync.StateDir, "state.json"), []byte("{garbage"), 0o600))
		must(t, os.Remove(filepath.Join(root, vaultsync.StateDir, "state.json.bak")))
	})
	a.cycle()
	if !containsLog(a.logs, "sync state was corrupt") {
		t.Fatalf("no notice: %v", a.logs)
	}
	if m, _ := filepath.Glob(filepath.Join(a.root, vaultsync.StateDir, "state.json.corrupt-*")); len(m) != 1 {
		t.Fatal("corrupt state not kept aside")
	}
	a.wantMissing(k("gone.md"))
	a.wantFile(k("old.md"), "newer from b\n")
}

func (v *vault) must(err error) {
	v.t.Helper()
	if err != nil {
		v.t.Fatal(err)
	}
}
