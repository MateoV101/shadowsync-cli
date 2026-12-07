package termrec

import (
	"bytes"
	"encoding/base64"
	"math/rand"
	"strings"
	"testing"
)

func mark(nonce, kind string, f ...string) string {
	return "\x1b]6973;" + nonce + ";" + kind + ";" + strings.Join(f, ";") + "\a"
}

func start(nonce, cwd, cmd string) string {
	return mark(nonce, "S", base64.StdEncoding.EncodeToString([]byte(cwd)), base64.StdEncoding.EncodeToString([]byte(cmd)))
}

const n = "abc123"

var session = "prompt$ " + start(n, "/v/acme", "nmap -sV 10.0.0.5") +
	"Starting Nmap\r\n22/tcp open ssh\r\n" + mark(n, "E", "0") +
	"prompt$ " + mark(n, "E", "0") +
	"prompt$ " + start(n, "/v/acme/notes", "false") + mark(n, "E", "1") +
	"prompt$ " + start(n, "/v/acme", "cat evil") +
	"x" + start("wrong", "/", "rm -rf /") + "y" +
	mark(n, "E", "0") + "prompt$ "

func run(t *testing.T, chunks [][]byte) ([]Command, string) {
	t.Helper()
	var out bytes.Buffer
	var got []Command
	p := NewParser(&out, n, 1<<20)
	p.OnCommand = func(c Command) { got = append(got, c) }
	for _, c := range chunks {
		if _, err := p.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	must(t, p.Close())
	return got, out.String()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, got []Command, out string) {
	t.Helper()
	if len(got) != 3 {
		t.Fatalf("commands: %+v", got)
	}
	if got[0].Cmd != "nmap -sV 10.0.0.5" || got[0].CWD != "/v/acme" || got[0].Exit != 0 ||
		string(got[0].Output) != "Starting Nmap\r\n22/tcp open ssh\r\n" {
		t.Fatalf("first: %+v", got[0])
	}
	if got[1].Cmd != "false" || got[1].Exit != 1 || len(got[1].Output) != 0 || got[1].CWD != "/v/acme/notes" {
		t.Fatalf("second: %+v", got[1])
	}
	if got[2].Cmd != "cat evil" || !strings.Contains(string(got[2].Output), "wrong;S;") {
		t.Fatalf("forged marker became a command: %+v", got[2])
	}

	if strings.Contains(out, "\x1b]6973;"+n) || !strings.Contains(out, "\x1b]6973;wrong") ||
		!strings.Contains(out, "22/tcp open ssh") || strings.Count(out, "prompt$ ") != 5 {
		t.Fatalf("passthrough: %q", out)
	}
}

func TestParserWhole(t *testing.T) {
	got, out := run(t, [][]byte{[]byte(session)})
	check(t, got, out)
}

func TestParserByteByByte(t *testing.T) {
	var cs [][]byte
	for i := range len(session) {
		cs = append(cs, []byte{session[i]})
	}
	got, out := run(t, cs)
	check(t, got, out)
}

func TestParserRandomChunks(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for range 300 {
		var cs [][]byte
		b := []byte(session)
		for len(b) > 0 {
			k := 1 + r.Intn(min(len(b), 40))
			cs = append(cs, b[:k])
			b = b[k:]
		}
		got, out := run(t, cs)
		check(t, got, out)
	}
}

func TestParserCapAndOpenAtEnd(t *testing.T) {
	var out bytes.Buffer
	var got []Command
	p := NewParser(&out, n, 10)
	p.OnCommand = func(c Command) { got = append(got, c) }
	_, _ = p.Write([]byte(start(n, "/v", "yes") + strings.Repeat("y\n", 100)))
	must(t, p.Close())
	if len(got) != 1 || got[0].Exit != -1 || len(got[0].Output) != 10 || !got[0].Truncated {
		t.Fatalf("%+v", got)
	}
	if out.Len() != 200 {
		t.Fatalf("passthrough lost output: %d", out.Len())
	}
}

func TestParserHeldBytesFlushedAtEOF(t *testing.T) {
	var out bytes.Buffer
	p := NewParser(&out, n, 10)
	_, _ = p.Write([]byte("tail\x1b]69"))
	if out.String() != "tail" {
		t.Fatalf("held too little: %q", out.String())
	}
	must(t, p.Close())
	if out.String() != "tail\x1b]69" {
		t.Fatalf("held bytes lost: %q", out.String())
	}
}

func TestParserFullScreen(t *testing.T) {
	got, _ := run(t, [][]byte{[]byte(start(n, "/v", "vim x") + "\x1b[?10"), []byte("49h...\x1b[?1049l" + mark(n, "E", "0"))})
	if len(got) != 1 || !got[0].FullScreen {
		t.Fatalf("%+v", got)
	}
	got, _ = run(t, [][]byte{[]byte(session)})
	for _, c := range got {
		if c.FullScreen {
			t.Fatalf("false full-screen: %+v", c)
		}
	}
}

func TestClean(t *testing.T) {
	in := "\x1b[1;32mok\x1b[0m line   \r\n" +
		"progress 10%\rprogress 50%\rprogress 100%\r\n" +
		"typo\b\b\bpo!\n" +
		"\x1b]0;title\x07after\x1b(Btab\there\n"
	want := "ok line\nprogress 100%\ntpo!\naftertab\there\n"
	if got := string(Clean([]byte(in))); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestHooksExist(t *testing.T) {
	for _, sh := range []string{"zsh", "bash"} {
		if !strings.Contains(Hooks(sh), "SS_REC_NONCE") {
			t.Fatal(sh)
		}
	}
	if Hooks("fish") != "" {
		t.Fatal("fish")
	}
}

func TestCleanDropsC1AndBidi(t *testing.T) {
	got := string(Clean([]byte("a\u009b31mb\u202ec\u0085d\tok\n")))
	if got != "abcd\tok\n" {
		t.Fatalf("%q", got)
	}
}

func FuzzParser(f *testing.F) {
	f.Add([]byte(session), uint16(0))
	f.Add([]byte(session), uint16(17))
	f.Add([]byte(start(n, "/v", "yes")+strings.Repeat("y\n", 50)), uint16(3))
	f.Add([]byte("tail\x1b]6973;abc123;S;"), uint16(9))
	f.Add([]byte("\x1b]6973;abc123;"+strings.Repeat("x", 5000)+"\a"), uint16(100))
	f.Add([]byte("out "+start("guess", "/", "rm -rf /")+mark("guess", "E", "0")), uint16(5))
	f.Fuzz(func(t *testing.T, in []byte, cut uint16) {
		const capOut = 64
		var out bytes.Buffer
		var got []Command
		p := NewParser(&out, n, capOut)
		p.OnCommand = func(c Command) { got = append(got, c) }
		k := int(cut) % (len(in) + 1)
		for _, chunk := range [][]byte{in[:k], in[k:]} {
			if w, err := p.Write(chunk); err != nil || w != len(chunk) {
				t.Fatalf("Write = %d, %v; want %d, nil", w, err, len(chunk))
			}
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if !subsequence(out.Bytes(), in) {
			t.Fatalf("passthrough %q is not a subsequence of the input", out.Bytes())
		}
		if !bytes.Contains(in, []byte(n)) && (len(got) != 0 || !bytes.Equal(out.Bytes(), in)) {
			t.Fatalf("no nonce in the input, yet %d commands / output changed", len(got))
		}
		for _, c := range got {
			if len(c.Output) > capOut {
				t.Fatalf("command output %d > cap %d", len(c.Output), capOut)
			}
			_ = Clean(c.Output)
		}
		_ = Clean(in)
	})
}

func subsequence(a, b []byte) bool {
	for _, c := range a {
		i := bytes.IndexByte(b, c)
		if i < 0 {
			return false
		}
		b = b[i+1:]
	}
	return true
}

func TestCleanKeepsIconGlyphs(t *testing.T) {
	in := " main  ok\u200b\n"
	if got := string(Clean([]byte(in))); got != " main  ok\n" {
		t.Fatalf("Clean = %q", got)
	}
}
