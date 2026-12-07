//go:build unix

package e2e

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-server/testserver/fakegh"
)

func buildSSVersion(t *testing.T, dir, ver string) []byte {
	t.Helper()
	out := filepath.Join(dir, "ss-"+ver)
	b, err := exec.Command("go", "build", "-ldflags", "-X main.version="+ver, "-o", out, "github.com/MateoV101/shadowsync-cli/cmd/ss").CombinedOutput()
	if err != nil {
		t.Fatalf("build ss %s: %v\n%s", ver, err, b)
	}
	data, err := os.ReadFile(out)
	must(t, err)
	return data
}

func tarGzFile(name string, b []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(b)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(b)
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func zipFiles(files map[string][]byte) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, b := range files {
		w, _ := zw.Create(n)
		_, _ = w.Write(b)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func releaseJSON(comp, ver string) []byte {
	b, _ := json.Marshal(map[string]string{"component": comp, "version": ver, "min_server": "1.0.0"})
	return b
}

func pluginManifestVersion(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".obsidian/plugins/shadowsync/manifest.json"))
	must(t, err)
	var m struct{ Version string }
	must(t, json.Unmarshal(b, &m))
	return m.Version
}

func TestUpdateFromServerRecommendation(t *testing.T) {
	work := t.TempDir()
	oldBin := buildSSVersion(t, work, "1.0.0")
	newBin := buildSSVersion(t, work, "1.0.1")
	asset := fmt.Sprintf("ss_1.0.1_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archive := tarGzFile("ss", newBin)

	gh := fakegh.New()
	ghs := httptest.NewServer(gh)
	t.Cleanup(ghs.Close)
	gh.Add(fakegh.Release{Repo: "shadowsync-cli", Tag: "v1.0.1", Published: time.Now(), Files: map[string][]byte{
		"release.json": releaseJSON("ss", "1.0.1"), asset: archive}})
	manifest, _ := json.Marshal(map[string]any{"id": "shadowsync", "name": "ShadowSync", "version": "1.0.1", "minAppVersion": "1.5.0"})
	gh.Add(fakegh.Release{Repo: "shadowsync-obsidian-plugin", Tag: "1.0.1", Published: time.Now(), Files: map[string][]byte{
		"release.json":                releaseJSON("plugin", "1.0.1"),
		"shadowsync-plugin_1.0.1.zip": zipFiles(map[string][]byte{"manifest.json": manifest, "main.js": []byte("module.exports = {}"), "styles.css": []byte("")})}})

	h, con, key := cliEngagementOn(t, Start(t, Options{EnrollRate: 100, Version: "1.0.0", ReleasesAPI: ghs.URL}))
	con.want(200, "POST", "settings/updates/check", map[string]any{})
	m := h.machine(t)
	m.join(key)
	root := filepath.Join(m.home, "acme")

	bin := filepath.Join(m.home, "bin")
	must(t, os.MkdirAll(bin, 0o755))
	ss := filepath.Join(bin, "ss")
	must(t, os.WriteFile(ss, oldBin, 0o755))
	run := func(exe string, env []string, args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		cmd.Dir = root
		cmd.Env = append(append([]string{}, m.env...), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	local := []string{"SS_RELEASES_URL=" + ghs.URL}

	out, err := run(ss, local, "version")
	if err != nil || !strings.Contains(out, "ss 1.0.0") || !strings.Contains(out, "server 1.0.0") || !strings.Contains(out, "ss 1.0.1 is available") {
		t.Fatalf("ss version: %v\n%s", err, out)
	}
	out, err = run(ss, local, "version", "--json")
	var rep struct {
		Server struct {
			SS     struct{ Version string }
			Client struct {
				UpdateAvailable bool `json:"update_available"`
			}
		}
	}
	if err != nil || json.Unmarshal([]byte(out), &rep) != nil || rep.Server.SS.Version != "1.0.1" || !rep.Server.Client.UpdateAvailable {
		t.Fatalf("ss version --json: %v\n%s", err, out)
	}

	if out, err := run(ss, nil, "update", "--yes"); err == nil || !strings.Contains(out, "only installs releases from GitHub") {
		t.Fatalf("download from a non-GitHub host: %v\n%s", err, out)
	}
	if out, err := run(ss, local, "update", "--check"); err != nil || !strings.Contains(out, "Update ss 1.0.0 → 1.0.1") {
		t.Fatalf("update --check: %v\n%s", err, out)
	}
	link := filepath.Join(m.home, "ss-link")
	must(t, os.Symlink(ss, link))
	if out, err := run(link, local, "update", "--yes"); err == nil || !strings.Contains(out, "symlink") {
		t.Fatalf("symlinked install: %v\n%s", err, out)
	}

	tampered := bytes.Clone(archive)
	tampered[len(tampered)/2] ^= 0xff
	gh.SetFile("shadowsync-cli", "v1.0.1", asset, tampered)
	if out, err := run(ss, local, "update", "--yes"); err == nil || !strings.Contains(out, "checksum") {
		t.Fatalf("tampered download: %v\n%s", err, out)
	}
	if b, _ := os.ReadFile(ss); !bytes.Equal(b, oldBin) {
		t.Fatal("ss was replaced by a download that failed its checksum")
	}
	gh.SetFile("shadowsync-cli", "v1.0.1", asset, archive)

	if v := pluginManifestVersion(t, root); v != "1.0.0" {
		t.Fatalf("plugin before update: %s", v)
	}
	out, err = run(ss, local, "update", "--yes")
	if err != nil || !strings.Contains(out, "installed ss 1.0.1") {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if v, err := run(ss, nil, "--version"); err != nil || strings.TrimSpace(v) != "ss 1.0.1" {
		t.Fatalf("after update: %v %q", err, v)
	}
	if v := pluginManifestVersion(t, root); v != "1.0.1" {
		t.Fatalf("plugin after update: %s\n%s", v, out)
	}
	if out, err := run(ss, local, "update", "--check"); err != nil || !strings.Contains(out, "ss 1.0.1 is what this server recommends") {
		t.Fatalf("second check: %v\n%s", err, out)
	}
	devs := con.wantList("devices")
	seen := false
	for _, d := range devs {
		if d["client_version"] == "1.0.1" && d["plugin_version"] == "1.0.1" {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("server didn't record ss 1.0.1 with plugin 1.0.1: %v", devs)
	}
}

func (c *consoleClient) wantList(path string) []map[string]any {
	c.t.Helper()
	resp, err := c.hc.Get(c.base + "/console/api/" + path)
	must(c.t, err)
	defer resp.Body.Close()
	var out []map[string]any
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		c.t.Fatalf("GET %s: %d", path, resp.StatusCode)
	}
	return out
}
