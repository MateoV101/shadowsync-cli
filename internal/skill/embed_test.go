package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallPersonalizes(t *testing.T) {
	dir := t.TempDir()
	if err := Install(dir, "alice"); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(filepath.Join(dir, "shadowsync"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "<me>") || strings.Contains(string(b), "ss:identity") {
			t.Errorf("%s still has placeholders", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "shadowsync", "SKILL.md"))
	for _, want := range []string{"**You are operator `alice`.**", "operators/alice/collected/raw/<tool>/", "Read teammates' work before repeating it", "engagement/objective.md"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("SKILL.md missing %q", want)
		}
	}
}

func TestPersonalizeWithoutName(t *testing.T) {
	src, _ := ReadFile("SKILL.md")
	for _, me := range []string{"", "../x", "Alice Smith"} {
		out := string(Personalize(src, me))
		if strings.Contains(out, "ss:identity") || !strings.Contains(out, "`<me>` below is your operator name") {
			t.Errorf("Personalize(%q) mangled the fallback", me)
		}
	}
}
