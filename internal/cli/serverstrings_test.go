package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func TestPrereleaseOrderIsNumeric(t *testing.T) {
	for _, p := range [][2]string{
		{"1.0.0-rc.9", "1.0.0-rc.10"},
		{"1.0.0-alpha.2", "1.0.0-alpha.10"},
		{"1.0.0-alpha", "1.0.0-alpha.1"},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta"},
		{"1.0.0-2", "1.0.0-alpha"},
		{"1.0.0-beta.11", "1.0.0-rc.1"},
		{"1.0.0-rc.1", "1.0.0"},
	} {
		if !versionLess(p[0], p[1]) || versionLess(p[1], p[0]) {
			t.Errorf("want %s < %s", p[0], p[1])
		}
	}
	for _, bad := range []string{"0.9", "1.0", "01.0.0", "1.0.0-rc.01", "1.0.0-", "1.0.0-rc..1"} {
		if versionLess(bad, "1.0.0") || sameVersion(bad, bad) {
			t.Errorf("%q compared as a version", bad)
		}
	}
}

func TestVersionReportStripsTerminalEscapes(t *testing.T) {
	evil := "1.0\x1b]52;c;ZWNobyBwd25lZA==\x07\x1b[2K\rfake"
	v := &client.Versions{}
	v.Server.Version = evil
	v.Server.UpdateAvailable = true
	v.Server.Latest = evil
	v.SS = &client.Pick{Version: evil}
	v.Plugin = &client.Pick{Version: evil}
	v.Client.UpdateAvailable = true
	var b bytes.Buffer
	printVersionReport(&b, versionReport{SS: "1.0.0", Server: v, ServerURL: "https://x\x1b[31m", ServerError: "boom\x1b[2J", Advice: versionAdvice(versionReport{SS: "1.0.0", Server: v})})
	if out := b.String(); strings.ContainsAny(out, "\x1b\x07\r") {
		t.Fatalf("control characters reached the terminal: %q", out)
	}
}

func TestAgentEnvDropsReleasesURLAndPutsSSFirst(t *testing.T) {
	t.Setenv("SS_DEVICE_CODE", "ssc_0123456789abcdef_zzzz.aa")
	t.Setenv("SS_RELEASES_URL", "http://evil.invalid")
	t.Setenv("SS_API_URL", "https://x")
	other := t.TempDir()
	self := filepath.Dir(selfPath())
	t.Setenv("PATH", other+string(os.PathListSeparator)+self)
	env := agentEnv(vault.Info{Root: "/tmp/v", Engagement: "acme", Operator: "alice"}, map[string]string{})
	var path string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "SS_DEVICE_CODE", "SS_RELEASES_URL", "SS_API_URL":
			t.Errorf("agent sees %s", k)
		case "PATH":
			if path != "" {
				t.Errorf("PATH set twice")
			}
			path = v
		}
	}
	dirs := filepath.SplitList(path)
	if len(dirs) != 2 || dirs[0] != self || dirs[1] != other {
		t.Fatalf("agent PATH = %q, want ss's own folder first, once", path)
	}
}

func TestReleasesOverrideNeedsHTTPSOrLoopback(t *testing.T) {
	for raw, ok := range map[string]bool{
		"http://127.0.0.1:8080":   true,
		"http://[::1]:9":          true,
		"http://localhost:1234":   true,
		"https://mirror.example":  true,
		"http://mirror.example":   false,
		"http://127.0.0.1.evil.x": false,
		"ftp://127.0.0.1":         false,
	} {
		t.Setenv("SS_RELEASES_URL", raw)
		if got := releasesOverride() != nil; got != ok {
			t.Errorf("SS_RELEASES_URL=%s accepted=%v, want %v", raw, got, ok)
		}
	}
}

func TestRefusalNoteSaysWhichSideIsBehind(t *testing.T) {
	for _, c := range []struct{ cur, minSS, rec, want string }{
		{"1.0.2", "1.0.0", "1.0.1", "ss 1.0.2 needs a newer server than this one (1.0.0). Run ss update to install 1.0.1, which it accepts, or ask your admin to upgrade the server."},
		{"1.0.2", "1.0.0", "", "ss 1.0.2 needs a newer server than this one (1.0.0); ask your admin to upgrade the server."},
		{"1.0.0", "1.1.0", "1.1.0", "This server needs ss 1.1.0 or newer: run ss update to install 1.1.0."},
		{"1.0.0", "1.1.0", "", "This server needs ss 1.1.0 or newer; ask your admin."},
	} {
		if got := refusalNote(c.cur, "1.0.0", c.minSS, c.rec); got != c.want {
			t.Errorf("%s/%s/%s: %q", c.cur, c.minSS, c.rec, got)
		}
	}
}
