package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func TestReleaseURLs(t *testing.T) {
	t.Setenv(releasesURLEnv, "")
	for u, ok := range map[string]bool{
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":                    true,
		"https://github.com/mateov101/shadowsync-cli/releases/download/1.0.1/ss.tar.gz":                     true,
		"https://github.com/someone/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":                      false,
		"https://github.com/MateoV101/other-tool/releases/download/v1.0.1/ss.tar.gz":                        false,
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.0/ss.tar.gz":                    false,
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/other.tar.gz":                 false,
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/x/ss.tar.gz":                  false,
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz?x=1":                false,
		"https://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/%2e%2e/ss.tar.gz":             false,
		"https://user@github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":               false,
		"https://github.com:8443/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":               false,
		"http://github.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":                     false,
		"https://github.com/MateoV101/shadowsync-cli/archive/main.zip":                                      false,
		"https://objects.githubusercontent.com/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz": false,
		"https://evil.example/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":                  false,
		"https://github.com.evil.example/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss.tar.gz":       false,
	} {
		if _, err := releaseURL(u, "shadowsync-cli", "1.0.1", "ss.tar.gz"); (err == nil) != ok {
			t.Errorf("releaseURL(%q) = %v, want ok=%v", u, err, ok)
		}
	}
	for h, ok := range map[string]bool{
		"https://objects.githubusercontent.com/x":        true,
		"https://release-assets.githubusercontent.com/x": true,
		"https://github.com/x":                           true,
		"http://objects.githubusercontent.com/x":         false,
		"https://evil.example/x":                         false,
	} {
		u, _ := url.Parse(h)
		if got := hostAllowed(u, true) == nil; got != ok {
			t.Errorf("redirect to %q allowed = %v, want %v", h, got, ok)
		}
	}
}

func TestDownloadTrustsReleaseChecksums(t *testing.T) {
	name := expectedAsset("shadowsync-cli", "1.0.1")[0]
	good, evil := []byte("genuine release archive"), []byte("archive from somewhere else")
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	files := map[string][]byte{
		"/MateoV101/shadowsync-cli/releases/download/v1.0.1/" + name:       good,
		"/MateoV101/shadowsync-cli/releases/download/v1.0.1/checksums.txt": []byte(sum(good) + "  " + name + "\n"),
		"/someone/shadowsync-cli/releases/download/v1.0.1/" + name:         evil,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/redirect-away":
			http.Redirect(w, r, "/someone/shadowsync-cli/releases/download/v1.0.1/"+name, http.StatusFound)
		case files[r.URL.Path] != nil:
			_, _ = w.Write(files[r.URL.Path])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv(releasesURLEnv, srv.URL)
	asset := srv.URL + "/MateoV101/shadowsync-cli/releases/download/v1.0.1/" + name
	get := func(d client.Download, version string) ([]byte, error) {
		var b bytes.Buffer
		err := download(context.Background(), &d, "shadowsync-cli", version, &b)
		return b.Bytes(), err
	}
	if b, err := get(client.Download{Name: name, URL: asset, SHA256: sum(good)}, "1.0.1"); err != nil || !bytes.Equal(b, good) {
		t.Fatalf("genuine download: %v", err)
	}
	if _, err := get(client.Download{Name: name, URL: asset, SHA256: sum(evil)}, "1.0.1"); err == nil || !strings.Contains(err.Error(), "checksums.txt") {
		t.Fatalf("server checksum that disagrees with the release: %v", err)
	}
	files["/MateoV101/shadowsync-cli/releases/download/v1.0.1/"+name] = evil
	if _, err := get(client.Download{Name: name, URL: asset, SHA256: sum(evil)}, "1.0.1"); err == nil {
		t.Fatal("swapped archive with a matching server checksum was accepted")
	}
	files["/MateoV101/shadowsync-cli/releases/download/v1.0.1/"+name] = good
	if _, err := get(client.Download{Name: name, URL: srv.URL + "/someone/shadowsync-cli/releases/download/v1.0.1/" + name, SHA256: sum(evil)}, "1.0.1"); err == nil {
		t.Fatal("another owner's release was accepted")
	}
	if _, err := get(client.Download{Name: name, URL: asset, SHA256: sum(good)}, "1.0.2"); err == nil {
		t.Fatal("a release under another version's name was accepted")
	}
	if _, err := get(client.Download{Name: "ss_1.0.1_plan9_386.tar.gz", URL: srv.URL + "/MateoV101/shadowsync-cli/releases/download/v1.0.1/ss_1.0.1_plan9_386.tar.gz"}, "1.0.1"); err == nil {
		t.Fatal("another platform's archive was accepted")
	}
	if _, err := get(client.Download{Name: name, URL: asset}, ""); err == nil {
		t.Fatal("a download with no version was accepted")
	}
	u, _ := url.Parse(srv.URL + "/redirect-away")
	if _, err := fetchRelease(context.Background(), u, "shadowsync-cli", "1.0.1", name, maxDownload, io.Discard); err == nil {
		t.Fatal("a redirect to another owner's release was followed")
	}
}

func TestKnownVaultsOnlyThisSSHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SS_VAULT", "")
	vaults := t.TempDir()
	t.Setenv("SS_VAULTS_DIR", vaults)
	mine, other, plain := filepath.Join(vaults, "mine"), filepath.Join(vaults, "other"), filepath.Join(vaults, "plain")
	ssHome := filepath.Join(home, "ss")
	for root, h := range map[string]string{mine: ssHome, other: filepath.Join(home, "elsewhere"), plain: ""} {
		if err := os.MkdirAll(filepath.Join(root, vaultsync.StateDir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(pluginDir(root), 0o755); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]string{"ssHome": h})
		if err := os.WriteFile(filepath.Join(pluginDir(root), "data.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SS_HOME", ssHome)
	if got := knownVaults(); len(got) != 1 || filepath.Base(got[0]) != "mine" {
		t.Fatalf("with SS_HOME: %v", got)
	}
	t.Setenv("SS_HOME", "")
	if got := knownVaults(); len(got) != 1 || filepath.Base(got[0]) != "plain" {
		t.Fatalf("without SS_HOME: %v", got)
	}
}

func TestDevSymlinkSparesTheShadowsyncLink(t *testing.T) {
	dir := t.TempDir()
	ss := filepath.Join(dir, binaryName())
	if err := os.WriteFile(ss, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "shadowsync")
	dev := filepath.Join(dir, "ss-dev")
	if err := os.Symlink(binaryName(), alias); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := os.Symlink(ss, dev); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{ss: false, alias: false, dev: true, filepath.Join(dir, "missing"): false} {
		if got := devSymlink(p); got != want {
			t.Errorf("devSymlink(%s) = %v, want %v", filepath.Base(p), got, want)
		}
	}
}
