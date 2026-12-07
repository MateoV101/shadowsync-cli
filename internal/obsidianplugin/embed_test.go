package obsidianplugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestInstallKeepsNewerCopy(t *testing.T) {
	dir := t.TempDir()
	if err := Install(dir); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, ID, "main.js")
	_ = os.WriteFile(filepath.Join(dir, ID, "manifest.json"), []byte(`{"version":"99.0.0"}`), 0o644)
	_ = os.WriteFile(main, []byte("// newer"), 0o644)
	if err := Install(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(main); string(b) != "// newer" {
		t.Fatal("a newer installed plugin was overwritten")
	}
	_ = os.WriteFile(filepath.Join(dir, ID, "manifest.json"), []byte(`{"version":"0.0.1"}`), 0o644)
	if err := Install(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(main); !strings.Contains(string(b), "ShadowSync") {
		t.Fatal("an older plugin wasn't replaced")
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.6.0", "0.5.9", true}, {"0.6.0", "0.6.0", false}, {"0.10.0", "0.9.0", true}, {"1", "0.9.9", true}, {"0.5", "0.5.1", false}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%s,%s)", c.a, c.b)
		}
	}
}

func TestEmbeddedManifest(t *testing.T) {
	b, err := files.ReadFile("shadowsync/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if m.ID != ID {
		t.Errorf("manifest id %q, want %q", m.ID, ID)
	}
	if !regexp.MustCompile(`^\d+(\.\d+)*$`).MatchString(m.Version) || Version() != m.Version {
		t.Errorf("manifest version %q (Version() = %q)", m.Version, Version())
	}
	for _, f := range []string{"main.js", "styles.css"} {
		if b, err := files.ReadFile("shadowsync/" + f); err != nil || len(b) == 0 {
			t.Errorf("%s missing from the embedded plugin: %v", f, err)
		}
	}
}
