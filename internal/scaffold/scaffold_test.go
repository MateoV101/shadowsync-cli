package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/scope"
)

func TestScaffold(t *testing.T) {
	root := t.TempDir()
	wrote, err := Write(root, "acme", "lead", time.Now())
	if err != nil || len(wrote) != 6 {
		t.Fatalf("wrote %v %v", wrote, err)
	}
	sc, _ := scope.Load(filepath.Join(root, ScopePath))
	if sc.Set() {
		t.Fatal("template scope must read as not set")
	}
	d, _ := os.ReadFile(filepath.Join(root, DashboardPath))
	if strings.Contains(string(d), "```dataview") || strings.Count(string(d), "```query") != 9 {
		t.Fatalf("dashboard:\n%s", d)
	}
	for _, p := range []string{ObjectivePath, RulesPath, ContactsPath, "facts/assets/.keep", "context/.keep"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("%s not created", p)
		}
	}

	_ = os.WriteFile(filepath.Join(root, ReadmePath), []byte("mine"), 0o644)
	if wrote, _ := Write(root, "acme", "lead", time.Now()); len(wrote) != 0 {
		t.Fatalf("rewrote %v", wrote)
	}
	if b, _ := os.ReadFile(filepath.Join(root, ReadmePath)); string(b) != "mine" {
		t.Fatal("overwrote README")
	}
}

func TestSkeleton(t *testing.T) {
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	files := Skeleton("alice", now)
	for _, p := range []string{"status.md", "my-notes.md", "leads.md", "questions.md", "cleanup.md",
		"assets/.keep", "agent-notes/.keep", "collected/raw/.keep", "collected/target-files/.keep",
		"collected/attachments/.keep", "collected/not-synced/README.md"} {
		if _, ok := files["operators/alice/"+p]; !ok {
			t.Errorf("missing operators/alice/%s", p)
		}
	}
	if len(files) != 11 {
		t.Errorf("%d files", len(files))
	}
	if s := files["operators/alice/status.md"]; !strings.Contains(s, "owner: alice\nupdated: 2026-11-19T10:00:00Z\n") {
		t.Errorf("status.md:\n%s", s)
	}
}
