package e2e

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveCLI(t *testing.T) {
	h, _, aliceKey := cliEngagement(t)
	adminKey := h.CreateEnrollCode(t, "admin")
	admin := h.machine(t)
	admin.ok(admin.home, nil, "login", h.EnrollURL, adminKey)
	alice := h.machine(t)
	alice.join(aliceKey)
	root := filepath.Join(alice.home, "acme")
	note := filepath.Join(root, "operators/alice/assets/n.md")
	must(t, os.MkdirAll(filepath.Dir(note), 0o755))
	must(t, os.WriteFile(note, []byte(strings.Repeat("recon notes\n", 200)), 0o644))
	alice.ok(root, nil, "sync")

	alice.fails(root, nil, "not allowed", "eng", "archive", "acme", "--yes")
	admin.fails(admin.home, nil, "Usage", "eng", "archive")
	admin.fails(admin.home, nil, "--yes", "eng", "archive", "acme")
	out := admin.ok(admin.home, nil, "eng", "archive", "acme", "--yes")
	if !strings.Contains(out, "Archived acme") || !strings.Contains(out, "smaller") {
		t.Fatalf("archive output:\n%s", out)
	}
	out = admin.ok(admin.home, nil, "eng", "list")
	if !strings.Contains(out, "archived") {
		t.Fatalf("eng list:\n%s", out)
	}

	must(t, os.WriteFile(note, []byte("edited offline"), 0o644))
	alice.fails(root, nil, "archived on", "sync")
	if b, _ := os.ReadFile(note); string(b) != "edited offline" {
		t.Fatalf("local edit lost: %q", b)
	}
	if _, err := os.Stat(filepath.Join(root, "operators/alice/status.md")); err != nil {
		t.Fatal("local files removed")
	}

	zipPath := filepath.Join(admin.home, "acme.zip")
	out = admin.ok(admin.home, nil, "eng", "export", "acme", "--output", zipPath)
	if !strings.Contains(out, "Exported acme") {
		t.Fatalf("export:\n%s", out)
	}
	zb, err := os.ReadFile(zipPath)
	must(t, err)
	zr, err := zip.NewReader(bytes.NewReader(zb), int64(len(zb)))
	must(t, err)
	found := false
	for _, f := range zr.File {
		found = found || f.Name == "operators/alice/assets/n.md"
	}
	if !found {
		t.Fatal("export lacks the note")
	}

	admin.ok(admin.home, nil, "eng", "restore", "acme")
	alice.ok(root, nil, "sync")
	snap, _, err := h.Snapshot(ctx, "acme")
	must(t, err)
	sum := sha256.Sum256([]byte("edited offline"))
	pushed := false
	for _, f := range snap {
		pushed = pushed || (f.Path == "operators/alice/assets/n.md" && f.ETag == hex.EncodeToString(sum[:]))
	}
	if !pushed {
		t.Fatal("edit not pushed after restore")
	}
}
