package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func TestSyncHoldsMassDeletesUntilAllowed(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	for i := range 12 {
		a.write(fmtSprintf("operators/alice/loot/%02d.md", i), "loot")
	}
	for i := range 4 {
		a.write(fmtSprintf("operators/alice/keep/%d.md", i), "keep")
	}
	a.cycle()
	must(t, os.RemoveAll(a.path("operators/alice/loot")))
	if r := a.cycle(); r.Deleted != 0 {
		t.Fatalf("mass delete went through: %+v (logs %v)", r, a.logs)
	}
	if got := serverPaths(t, ops["alice"]); len(got) != 16 {
		t.Fatalf("server has %d files, want 16", len(got))
	}
	if held := a.s.Held(); held.Deletes != 12 || held.Tracked != 16 {
		t.Fatalf("held = %+v", held)
	}
	if !containsLog(a.logs, "--allow-deletes") {
		t.Fatalf("no hint about --allow-deletes: %v", a.logs)
	}
	a.cycle()
	if got := serverPaths(t, ops["alice"]); len(got) != 16 {
		t.Fatalf("held deletes leaked on the next cycle: %d files", len(got))
	}

	held, err := vaultsync.ApproveHeldDeletes(a.root)
	must(t, err)
	if held.Deletes != 12 {
		t.Fatalf("approved %+v", held)
	}
	if r := a.cycle(); r.Deleted != 12 {
		t.Fatalf("approved deletes: %+v (logs %v)", r, a.logs)
	}
	if got := serverPaths(t, ops["alice"]); len(got) != 4 {
		t.Fatalf("server has %v", got)
	}
	if held := a.s.Held(); held.Deletes != 0 {
		t.Fatalf("still held: %+v", held)
	}
}

func TestSyncApprovalCoversOnlyTheHeldSet(t *testing.T) {
	t.Parallel()
	h := Start(t, Options{})
	_, ops := h.Engagement("acme", "alice")
	a := openVault(t, ops["alice"], "acme")
	for i := range 4 {
		a.write(fmtSprintf("context/hosts/h%d.md", i), "host")
	}
	for i := range 20 {
		a.write(fmtSprintf("operators/alice/n%02d.md", i), "note")
	}
	a.cycle()
	must(t, os.RemoveAll(a.path("context")))
	a.cycle()
	if held := a.s.Held(); held.Deletes != 4 || held.Folder != "context" {
		t.Fatalf("a whole top-level folder vanishing wasn't held: %+v", held)
	}
	_, err := vaultsync.ApproveHeldDeletes(a.root)
	must(t, err)
	for i := range 10 {
		must(t, os.Remove(a.path(fmtSprintf("operators/alice/n%02d.md", i))))
	}
	if r := a.cycle(); r.Deleted != 0 {
		t.Fatalf("approval of 4 deletes let %d through", r.Deleted)
	}
	if held := a.s.Held(); held.Deletes != 14 {
		t.Fatalf("held = %+v", held)
	}

	must(t, os.Remove(a.path("operators/alice/n10.md")))
	b := openVault(t, h.NewDevice(ops["alice"]), "acme")
	b.cycle()
	must(t, os.Remove(b.path("operators/alice/n11.md")))
	if r := b.cycle(); r.Deleted != 1 {
		t.Fatalf("a single delete was held: %+v (logs %v)", r, b.logs)
	}
}

func TestCLISyncAllowDeletes(t *testing.T) {
	t.Parallel()
	h, alice, _, aRoot, _ := twoOperators(t)
	dir := filepath.Join(aRoot, "operators", "alice", "loot")
	must(t, os.MkdirAll(dir, 0o755))
	for i := range 12 {
		must(t, os.WriteFile(filepath.Join(dir, fmtSprintf("%02d.md", i)), []byte("x"), 0o644))
	}
	alice.ok(aRoot, nil, "sync", "--now")
	c := h.LoginCode(h.CreateEnrollCode(t, "lead"))
	before := len(serverPaths(t, c))
	must(t, os.RemoveAll(dir))
	out := alice.ok(aRoot, nil, "sync", "--now")
	if !strings.Contains(out, "--allow-deletes") || len(serverPaths(t, c)) != before {
		t.Fatalf("mass delete not held (%d -> %d files):\n%s", before, len(serverPaths(t, c)), out)
	}
	b, err := os.ReadFile(filepath.Join(aRoot, vaultsync.StateDir, "held-deletes.json"))
	must(t, err)
	var held vaultsync.Held
	must(t, json.Unmarshal(b, &held))
	if held.Deletes != 12 {
		t.Fatalf("held-deletes.json: %s", b)
	}
	if st := alice.ok(aRoot, nil, "status"); !strings.Contains(st, "12 on hold") {
		t.Fatalf("ss status doesn't show the hold:\n%s", st)
	}
	out = alice.ok(aRoot, nil, "sync", "--allow-deletes")
	if after := len(serverPaths(t, c)); after != before-12 {
		t.Fatalf("--allow-deletes: %d -> %d files\n%s", before, after, out)
	}
	if _, err := os.Stat(filepath.Join(aRoot, vaultsync.StateDir, "held-deletes.json")); !os.IsNotExist(err) {
		t.Fatalf("held-deletes.json left behind: %v", err)
	}
	if st := alice.ok(aRoot, nil, "status"); strings.Contains(st, "on hold") {
		t.Fatalf("ss status still shows a hold:\n%s", st)
	}
}
