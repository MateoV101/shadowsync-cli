package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func usageFailure(t *testing.T, args ...string) (string, []string) {
	t.Helper()
	err := dispatch(context.Background(), args[0], args[1:])
	var ee *exitError
	if !errors.As(err, &ee) || ee.code != 2 {
		t.Fatalf("ss %s: want a usage error (exit 2), got %v", strings.Join(args, " "), err)
	}
	var he hinter
	if !errors.As(err, &he) {
		t.Fatalf("ss %s: no hint: %v", strings.Join(args, " "), err)
	}
	return he.Error(), he.Hints()
}

func TestUsageErrorsExit2(t *testing.T) {
	plainOutput(t)
	t.Setenv("SS_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"help", "nope"},
		{"nope", "--help"},
		{"eng"},
		{"eng", "bogus"},
		{"eng", "list", "x"},
		{"eng", "user"},
		{"eng", "user", "kick", "bob"},
		{"eng", "user", "add", "bob", "--role", "boss"},
		{"eng", "team", "add", "red", "--role", "owner"},
		{"eng", "create", "Bad Id"},
		{"eng", "archive"},
		{"broadcast"},
		{"broadcast", "--severity", "bad", "t"},
		{"broadcast", "--nope", "t"},
		{"user"},
		{"user", "create"},
		{"hooks"},
		{"hooks", "status", "x"},
		{"config", "bogus"},
		{"logout", "typo"},
		{"whoami", "x"},
		{"status", "x"},
		{"sync", "x"},
		{"version", "x"},
		{"update", "x"},
		{"inbox", "x"},
		{"inbox", "--limit", "many"},
		{"team", "delete"},
		{"team", "add", "red"},
		{"team", "status", "rita", "x"},
		{"team", "--since", "-1h"},
		{"login"},
		{"login", "a", "b", "c"},
		{"open", "a", "b"},
		{"terminal", "a", "b"},
	} {
		msg, hints := usageFailure(t, args...)
		joined := strings.Join(hints, "\n")
		if !strings.Contains(joined, "ss help") || strings.Contains(msg+joined, "flag provided") || strings.Contains(msg+joined, "Usage of") {
			t.Errorf("ss %s: %q %q", strings.Join(args, " "), msg, hints)
		}
	}
	msg, _ := usageFailure(t, "inbox", "--nope")
	if msg != "unknown option --nope" {
		t.Errorf("unknown option message: %q", msg)
	}
}

func TestDestructiveNeedsYesWithoutTTY(t *testing.T) {
	plainOutput(t)
	t.Setenv("SS_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"team", "delete", "red"},
		{"eng", "archive", "acme"},
		{"eng", "user", "remove", "bob", "--eng", "acme"},
		{"eng", "user", "rm", "bob", "--eng", "acme"},
		{"eng", "team", "remove", "red", "--eng", "acme"},
	} {
		msg, hints := usageFailure(t, args...)
		if !strings.HasPrefix(msg, "won't ") || !strings.Contains(strings.Join(hints, " "), "--yes") {
			t.Errorf("ss %s: %q %q", strings.Join(args, " "), msg, hints)
		}
	}
}

func TestWantsHelp(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		want bool
	}{
		{"inbox", []string{"--help"}, true},
		{"eng", []string{"user", "add", "-h"}, true},
		{"broadcast", []string{"--", "-h"}, false},
		{"config", []string{"claude", "args", "-h"}, false},
		{"config", []string{"codex", "env", "--help"}, false},
		{"config", []string{"claude", "--help"}, true},
	} {
		if got := wantsHelp(c.name, c.args); got != c.want {
			t.Errorf("wantsHelp(%s %q) = %v", c.name, c.args, got)
		}
	}
}

func TestFlagMessages(t *testing.T) {
	for in, want := range map[string]string{
		"flag provided but not defined: -nope":                 "unknown option --nope",
		"flag needs an argument: -limit":                       "--limit needs a value",
		`invalid value "x" for flag -limit: parse error`:       `invalid value "x" for --limit`,
		`invalid boolean value "maybe" for -json: parse error`: `invalid value "maybe" for --json`,
	} {
		if got := flagMessage(in); got != want {
			t.Errorf("flagMessage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDocsListEveryCommand(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "shadowsync-docs", "docs", "reference", "ss.md"))
	if err != nil {
		t.Skipf("no docs checkout: %v", err)
	}
	for topic := range helpTopics {
		name := topic
		if name == "teams" {
			name = "team list"
		}
		if !strings.Contains(string(b), "`ss "+name) {
			t.Errorf("ss.md doesn't mention `ss %s`", name)
		}
	}
}
