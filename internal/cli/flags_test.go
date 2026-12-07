package cli

import (
	"flag"
	"io"
	"slices"
	"testing"
)

func TestFlagsInterspersed(t *testing.T) {
	for _, args := range [][]string{
		{"--json", "acme", "--eng", "X"},
		{"acme", "--json", "--eng", "X"},
		{"--eng", "X", "acme", "--json"},
		{"--eng=X", "--json", "acme"},
		{"acme", "--eng", "X", "--json"},
	} {
		fs := flag.NewFlagSet("eng", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		asJSON := fs.Bool("json", false, "")
		eng := fs.String("eng", "", "")
		if err := parseArgs(fs, args); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		if !*asJSON || *eng != "X" || !slices.Equal(fs.Args(), []string{"acme"}) {
			t.Errorf("%q: json=%v eng=%q args=%q", args, *asJSON, *eng, fs.Args())
		}
	}
}

func TestParseArgsDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("team", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hours := fs.Float64("hours", 6, "")
	if err := parseArgs(fs, []string{"rita", "--hours", "24", "--", "--json", "x"}); err != nil {
		t.Fatal(err)
	}
	if *hours != 24 || !slices.Equal(fs.Args(), []string{"rita", "--json", "x"}) {
		t.Fatalf("hours=%v args=%q", *hours, fs.Args())
	}
	if err := parseArgs(fs, []string{"--nope"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}
