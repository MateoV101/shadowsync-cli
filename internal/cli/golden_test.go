package cli

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/vault"

	"github.com/MateoV101/shadowsync-cli/internal/client"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -run %s -update to create it)", err, t.Name())
	}
	if got != string(want) {
		t.Errorf("%s differs from %s (go test -run %s -update rewrites it):\n--- got\n%s\n--- want\n%s", name, path, t.Name(), got, want)
	}
}

func plainOutput(t *testing.T) {
	t.Helper()
	oldOut, oldErr, oldVersion := colorOut, colorErr, version
	colorOut, colorErr, version = false, false, "dev"
	t.Cleanup(func() { colorOut, colorErr, version = oldOut, oldErr, oldVersion })
	t.Setenv("SS_HOME", filepath.FromSlash("/ss-home"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SS_VAULTS_DIR", t.TempDir())
}

func TestHelpGolden(t *testing.T) {
	plainOutput(t)
	var b bytes.Buffer
	printOverview(&b)
	golden(t, "help/overview", b.String())
	topics := make([]string, 0, len(helpTopics))
	for k := range helpTopics {
		topics = append(topics, k)
	}
	sort.Strings(topics)
	for _, topic := range topics {
		b.Reset()
		if !printHelp(&b, topic) {
			t.Fatalf("no help for %s", topic)
		}
		golden(t, "help/"+topic, strings.ReplaceAll(b.String(), filepath.FromSlash("/ss-home/"), "/ss-home/"))
	}
	for alias, topic := range helpAliases {
		var a, w bytes.Buffer
		printHelp(&a, alias)
		printHelp(&w, topic)
		if a.String() != w.String() {
			t.Errorf("help %s differs from help %s", alias, topic)
		}
	}
}

func TestHomeGolden(t *testing.T) {
	plainOutput(t)
	here := &vault.Info{Root: "/v/acme", Engagement: "acme", Operator: "alice"}
	for _, c := range []struct {
		name  string
		st    homeState
		width int
	}{
		{"home/logged-out", homeState{}, 200},
		{"home/in-vault", homeState{loggedIn: true, who: "alice", server: "ss.example.com", here: here,
			engs: []client.Membership{{Engagement: "acme", Role: "operator"}, {Engagement: "globex", Role: "lead"}}}, 200},
		{"home/offline-narrow", homeState{loggedIn: true, who: "alice", server: "ss.example.com", offline: "server unreachable"}, 60},
		{"home/medium", homeState{loggedIn: true, who: "alice", server: "ss.example.com"}, 100},
	} {
		lines := homeLines(c.st, homeItems(c.st), 0, c.width)
		golden(t, c.name, strings.Join(lines, "\n")+"\n")
	}
}
