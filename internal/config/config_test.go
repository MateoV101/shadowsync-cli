package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
)

func TestCorruptConfigIsReported(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	t.Setenv("SS_VAULTS", "")
	t.Setenv("SS_VAULTS_DIR", "")
	if err := os.WriteFile(Path(), []byte(`{"vaults": {"acme": "/v/acme"`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load()
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(err.Error(), "damaged") || len(e.Hints()) == 0 {
		t.Fatalf("Load: %v", err)
	}
	if _, err := VaultsDir(); err == nil {
		t.Fatal("VaultsDir ignored a damaged config")
	}
}

func TestConfigVersion(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())

	if err := os.WriteFile(Path(), []byte(`{"vaults":{"acme":"/v/acme"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil || c.Vaults["acme"] != "/v/acme" {
		t.Fatalf("old config: %+v %v", c, err)
	}
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(Path()); !strings.Contains(string(b), `"version": 1`) {
		t.Fatalf("no version written: %s", b)
	}
	if err := os.WriteFile(Path(), []byte(`{"version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("a newer config format was accepted")
	}
}

func TestProfileRoundTrip(t *testing.T) {
	h := t.TempDir()
	t.Setenv("SS_HOME", h)
	p := Profile{PublicURL: "https://h:8444", APIURL: "https://h:8443", Operator: "alice", Device: "d1"}
	c := client.Credentials{Operator: "alice", Device: "d1", CertPEM: "cert", KeyPEM: "key", CAPEM: "ca"}
	if err := SaveProfile(p, c); err != nil {
		t.Fatal(err)
	}
	gp, gc, err := LoadProfile()
	if err != nil || gp.Operator != "alice" || gp.Version != ProfileVersion || gc.CertPEM != "cert" || gc.KeyPEM != "key" || gc.CAPEM != "ca" {
		t.Fatalf("got %+v %+v %v", gp, gc, err)
	}

	if err := os.Remove(filepath.Join(h, "cert.pem")); err != nil {
		t.Fatal(err)
	}
	if _, gc, err := LoadProfile(); err != nil || gc.CertPEM != "" {
		t.Fatalf("missing cert: %+v %v", gc, err)
	}

	if err := os.Mkdir(filepath.Join(h, "cert.pem"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadProfile(); err == nil {
		t.Fatal("unreadable cert.pem ignored")
	}
}

func TestLogoutRemovesOnlyOwnFiles(t *testing.T) {
	h := t.TempDir()
	t.Setenv("SS_HOME", h)
	for _, f := range []string{"profile.json", "cert.pem", "key.pem", "ca.pem", "config.json", ".profile.json.tmp", "agent/acme-claude-mcp.json"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(h, f)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(h, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Logout(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h); !os.IsNotExist(err) {
		t.Fatalf("empty ss home left behind: %v", err)
	}

	h = t.TempDir()
	t.Setenv("SS_HOME", h)
	for _, f := range []string{"profile.json", "notes.txt", "agent/other.json"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(h, f)), 0o700)
		if err := os.WriteFile(filepath.Join(h, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Logout(); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"profile.json": false, "notes.txt": true, "agent/other.json": true} {
		if _, err := os.Stat(filepath.Join(h, f)); (err == nil) != want {
			t.Errorf("%s: exists=%v, want %v", f, err == nil, want)
		}
	}
}

func TestVaultsDirEnv(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	t.Setenv("SS_VAULTS_DIR", "")
	t.Setenv("SS_VAULTS", "/old")
	if d, err := VaultsDir(); err != nil || d != "/old" {
		t.Fatalf("legacy SS_VAULTS: %q %v", d, err)
	}
	t.Setenv("SS_VAULTS_DIR", "/new")
	if d, err := VaultsDir(); err != nil || d != "/new" {
		t.Fatalf("SS_VAULTS_DIR: %q %v", d, err)
	}
}
