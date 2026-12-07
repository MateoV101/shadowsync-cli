package cli

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/config"
)

func TestConfigCommandRefusesDamagedConfig(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	bad := []byte(`{"agents": {`)
	if err := os.WriteFile(config.Path(), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := setLaunchDefault("claude", "args", []string{"--x"}); err == nil {
		t.Fatal("ss config saved over a damaged config")
	}
	if err := cmdConfig([]string{"vaults-dir", t.TempDir()}); err == nil {
		t.Fatal("ss config vaults-dir saved over a damaged config")
	}
	if b, _ := os.ReadFile(config.Path()); string(b) != string(bad) {
		t.Fatalf("config.json was rewritten: %s", b)
	}
}

func TestConfigShowsAllLaunchers(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	t.Setenv("NO_COLOR", "1")
	if err := setLaunchDefault("codex", "env", []string{"TOKEN=secret-value"}); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if err := cmdConfig(nil); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"claude", "codex", "terminal", "TOKEN", config.Path()} {
		if !strings.Contains(out, want) {
			t.Errorf("ss config output lacks %q:\n%s", want, out)
		}
	}
	one := captureStdout(t, func() {
		if err := cmdConfig([]string{"codex"}); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out+one, "secret-value") {
		t.Error("ss config printed an env value")
	}
	var he hinter
	if err := cmdConfig([]string{"nope"}); !errors.As(err, &he) || exitCode(err) != 2 || !strings.Contains(strings.Join(he.Hints(), " "), "Usage: ss config") {
		t.Errorf("ss config nope: %v, want the usage", err)
	}
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	defer func() { os.Stdout = old }()
	f()
	w.Close()
	os.Stdout = old
	return <-done
}

func TestConfigSeedAndJSON(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	t.Setenv("NO_COLOR", "1")
	captureStdout(t, func() {
		if err := cmdConfig(nil); err != nil {
			t.Fatal(err)
		}
	})
	b, err := os.ReadFile(config.Path())
	if err != nil {
		t.Fatalf("not seeded: %v", err)
	}
	for _, want := range []string{`"claude"`, `"codex"`, `"terminal"`, `"args": []`, `"env": {}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("seeded config lacks %s:\n%s", want, b)
		}
	}
	if err := setLaunchDefault("claude", "env", []string{"TOKEN=secret-value"}); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() {
		if err := cmdConfig([]string{"--json"}); err != nil {
			t.Fatal(err)
		}
	})
	if strings.Contains(out, "secret-value") || !strings.Contains(out, `"TOKEN": "•••"`) || !strings.Contains(out, `"vaults_dir"`) {
		t.Fatalf("--json: %s", out)
	}

	if err := setLaunchDefault("claude", "reset", nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(config.Path()); !strings.Contains(string(b), `"claude"`) {
		t.Fatalf("reset dropped claude: %s", b)
	}
}

func TestConfigEnvFromStdin(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	t.Setenv("NO_COLOR", "1")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old })
	_, _ = w.WriteString("p@ss w0rd\n")
	w.Close()
	captureStdout(t, func() {
		if err := setLaunchDefault("claude", "env", []string{"HTTPS_PROXY", "-"}); err != nil {
			t.Fatal(err)
		}
	})
	c, err := config.Load()
	if err != nil || c.Agents["claude"].Env["HTTPS_PROXY"] != "p@ss w0rd" {
		t.Fatalf("env %v %v", c.Agents["claude"].Env, err)
	}
}
