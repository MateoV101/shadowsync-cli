package obsidianplugin

import (
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const ID = "shadowsync"

//go:embed shadowsync
var files embed.FS

func Version() string {
	b, _ := files.ReadFile("shadowsync/manifest.json")
	return manifestVersion(b)
}

var Files = []string{"main.js", "manifest.json", "styles.css"}

func Install(pluginsDir string) error {
	embedded := map[string][]byte{}
	for _, f := range Files {
		b, err := files.ReadFile("shadowsync/" + f)
		if err != nil {
			return err
		}
		embedded[f] = b
	}
	return InstallFiles(pluginsDir, embedded)
}

func InstallFiles(pluginsDir string, src map[string][]byte) error {
	want := manifestVersion(src["manifest.json"])
	if want == "" {
		return errors.New("plugin manifest has no version")
	}
	dst := filepath.Join(pluginsDir, ID)
	if have, err := os.ReadFile(filepath.Join(dst, "manifest.json")); err == nil && newer(manifestVersion(have), want) {
		return nil
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, f := range Files {
		b, ok := src[f]
		if !ok {
			return errors.New("plugin is missing " + f)
		}
		tmp := filepath.Join(dst, "."+f+".new")
		if err := os.WriteFile(tmp, b, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, filepath.Join(dst, f)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

func manifestVersion(b []byte) string {
	var m struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(b, &m)
	return m.Version
}

func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}
