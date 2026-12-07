package cli

import (
	"errors"
	"flag"
	"io"
	"os"
	"strings"
)

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("ss "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

func flagTopic(fs *flag.FlagSet) string {
	if f := strings.Fields(strings.TrimPrefix(fs.Name(), "ss ")); len(f) > 0 {
		return f[0]
	}
	return ""
}

func parseArgs(fs *flag.FlagSet, args []string) error {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return flagError(fs, err)
		}
		rest := fs.Args()
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			pos = append(pos, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	if err := fs.Parse(append([]string{"--"}, pos...)); err != nil {
		return flagError(fs, err)
	}
	return nil
}

func flagError(fs *flag.FlagSet, err error) error {
	topic := flagTopic(fs)
	if errors.Is(err, flag.ErrHelp) {
		if !printHelp(os.Stdout, topic) {
			printOverview(os.Stdout)
		}
		return &exitError{code: 0}
	}
	return usageError(topic, flagMessage(err.Error()))
}

func flagMessage(msg string) string {
	long := func(name string) string { return "--" + strings.TrimLeft(name, "-") }
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		return "unknown option " + long(name)
	}
	if name, ok := strings.CutPrefix(msg, "flag needs an argument: "); ok {
		return long(name) + " needs a value"
	}
	for p, sep := range map[string]string{"invalid boolean value ": " for ", "invalid value ": " for flag "} {
		if rest, ok := strings.CutPrefix(msg, p); ok {
			if val, flagPart, ok := strings.Cut(rest, sep); ok {
				name, _, _ := strings.Cut(flagPart, ":")
				return "invalid value " + val + " for " + long(name)
			}
		}
	}
	if s, ok := strings.CutPrefix(msg, "bad flag syntax: "); ok {
		return "bad option " + s
	}
	return msg
}
