package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

var (
	colorOut = colorFor(os.Stdout)
	colorErr = colorFor(os.Stderr)
)

func plainTerminal() bool { return os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" }

func colorFor(f *os.File) bool { return !plainTerminal() && isTerminal(f) }

func paint(on bool, code, s string) string {
	if !on || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func bold(s string) string   { return paint(colorOut, "1", s) }
func dim(s string) string    { return paint(colorOut, "2", s) }
func accent(s string) string { return paint(colorOut, "38;5;208", s) }
func green(s string) string  { return paint(colorOut, "32", s) }

func okf(format string, a ...any) {
	fmt.Println(paint(colorOut, "32", "✓") + " " + fmt.Sprintf(format, a...))
}

func nextf(cmd string) {
	fmt.Println(dim("Next: ") + accent(cmd))
}

func heading(s string) { fmt.Println(bold(s)) }

func table(w io.Writer, headers []string, rows [][]string) {
	width := make([]int, len(headers))
	for i, h := range headers {
		width[i] = visibleLen(h)
	}
	for _, r := range rows {
		for i := range headers {
			if i < len(r) && visibleLen(r[i]) > width[i] {
				width[i] = visibleLen(r[i])
			}
		}
	}
	line := func(cells []string, hdr bool) {
		var b strings.Builder
		b.WriteString("  ")
		for i := range headers {
			c := ""
			if i < len(cells) {
				c = cells[i]
			}
			if hdr {
				c = dim(strings.ToUpper(c))
			}
			b.WriteString(c)
			if i < len(headers)-1 {
				b.WriteString(strings.Repeat(" ", width[i]-visibleLen(c)+3))
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
	line(headers, true)
	for _, r := range rows {
		line(r, false)
	}
}

func kv(w io.Writer, pairs ...[2]string) {
	n := 0
	for _, p := range pairs {
		n = max(n, len(p[0]))
	}
	for _, p := range pairs {
		fmt.Fprintf(w, "  %s%s  %s\n", dim(p[0]), strings.Repeat(" ", n-len(p[0])), p[1])
	}
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit status %d", e.code)
	}
	return e.err.Error()
}

func (e *exitError) Unwrap() error { return e.err }

type cliError struct {
	msg   string
	hints []string
}

func (e *cliError) Error() string { return e.msg }

func (e *cliError) Hints() []string { return e.hints }

type hinter interface {
	error
	Hints() []string
}

func hintErr(msg string, hints ...string) error { return &cliError{msg: msg, hints: hints} }

func printError(err error) {
	red := func(s string) string { return paint(colorErr, "1;31", s) }
	d := func(s string) string { return paint(colorErr, "2", s) }
	msg := err.Error()
	var he hinter
	if errors.As(err, &he) {
		fmt.Fprintln(os.Stderr, red("✗")+" "+he.Error())
		for _, h := range he.Hints() {
			fmt.Fprintln(os.Stderr, "  "+d(h))
		}
		return
	}
	fmt.Fprintln(os.Stderr, red("✗")+" "+msg)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func shortID(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}
