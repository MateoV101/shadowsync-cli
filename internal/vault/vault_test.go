package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/config"
)

func TestNestedVaultConfigIgnored(t *testing.T) {
	root := t.TempDir()
	write := func(dir, body string) {
		must := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		must(os.MkdirAll(filepath.Join(dir, ".shadowsync"), 0o755))
		must(os.WriteFile(filepath.Join(dir, ".shadowsync", "vault.json"), []byte(body), 0o644))
	}
	write(root, `{"engagement":"acme","operator":"alice"}`)
	inner := filepath.Join(root, "facts")
	write(inner, `{"engagement":"secret","operator":"alice"}`)
	got, vc, err := RootFrom(filepath.Join(inner, "x"))
	if err != nil || got != root || vc.Engagement != "acme" {
		t.Fatalf("got %q %+v %v", got, vc, err)
	}
	evil := t.TempDir()
	write(evil, `{"engagement":"x\u001b[2J","operator":"../../y"}`)
	if _, _, err := RootFrom(evil); err == nil {
		t.Fatal("malformed vault.json accepted")
	}
}

func TestRememberRefusesDamagedConfig(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	bad := []byte(`{"vaults": {"acme": "/v/acme"`)
	if err := os.WriteFile(config.Path(), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Remember("globex", "/v/globex"); err == nil {
		t.Fatal("Remember saved over a damaged config")
	}
	if _, err := PathFor("globex"); err == nil {
		t.Fatal("PathFor ignored a damaged config")
	}
	if b, _ := os.ReadFile(config.Path()); string(b) != string(bad) {
		t.Fatalf("config.json was rewritten: %s", b)
	}
}

func TestLoadChecksOperator(t *testing.T) {
	root := t.TempDir()
	if err := WriteConfig(root, Config{Engagement: "acme", Operator: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice, bob, nobody := &config.Profile{Operator: "alice"}, &config.Profile{Operator: "bob"}, &config.Profile{}
	if v, err := Load(filepath.Join(root, "sub"), alice); err != nil || v.Root != root || v.Operator != "alice" {
		t.Fatalf("own vault: %+v %v", v, err)
	}
	if _, err := Load(root, nil); err != nil {
		t.Fatalf("not logged in: %v", err)
	}
	for _, p := range []*config.Profile{bob, nobody} {
		if _, err := Load(root, p); err == nil {
			t.Fatalf("%q may not use alice's vault", p.Operator)
		}
	}
	if _, err := Load(t.TempDir(), alice); !errors.Is(err, ErrNotInVault) {
		t.Fatalf("outside a vault: %v", err)
	}
}
