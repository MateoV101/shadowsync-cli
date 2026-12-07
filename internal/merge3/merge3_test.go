package merge3

import (
	"math/rand"
	"strings"
	"testing"
)

func lines(s ...string) string { return strings.Join(s, "\n") + "\n" }

func TestMerge(t *testing.T) {
	base := lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo")
	cases := []struct {
		name, ours, theirs, want string
		ok                       bool
	}{
		{"different sections",
			lines("# Host", "ip: 10.0.0.5", "os: linux", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo"),
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "creds in vault"),
			lines("# Host", "ip: 10.0.0.5", "os: linux", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "creds in vault"), true},
		{"same change both sides",
			lines("# Host", "ip: 10.0.0.6", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo"),
			lines("# Host", "ip: 10.0.0.6", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "done"),
			lines("# Host", "ip: 10.0.0.6", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "done"), true},
		{"same line differently",
			lines("# Host", "ip: 10.0.0.7", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo"),
			lines("# Host", "ip: 10.0.0.8", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo"),
			"", false},
		{"adjacent lines conflict",
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh (OpenSSH 9)", "80 http", "", "## Notes", "todo"),
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http (nginx)", "", "## Notes", "todo"),
			"", false},
		{"both append at end",
			base + "a\n", base + "b\n", "", false},
		{"delete vs edit elsewhere",
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http", ""),
			lines("# Host", "ip: 10.0.0.9", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo"),
			lines("# Host", "ip: 10.0.0.9", "", "## Ports", "22 ssh", "80 http", ""), true},
		{"delete vs edit same part",
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http", ""),
			lines("# Host", "ip: 10.0.0.5", "", "## Ports", "22 ssh", "80 http", "", "## Notes", "todo!"),
			"", false},
	}
	for _, c := range cases {
		got, ok := Merge([]byte(base), []byte(c.ours), []byte(c.theirs))
		if ok != c.ok || (ok && string(got) != c.want) {
			t.Errorf("%s: ok=%v got\n%q\nwant\n%q", c.name, ok, got, c.want)
		}

		got2, ok2 := Merge([]byte(base), []byte(c.theirs), []byte(c.ours))
		if ok2 != ok || string(got2) != string(got) {
			t.Errorf("%s: not symmetric", c.name)
		}
	}
}

func TestMergeKeepsLineEndings(t *testing.T) {
	base := "a\r\nb\r\nc\r\nd\r\ne"
	ours := "A\r\nb\r\nc\r\nd\r\ne"
	theirs := "a\r\nb\r\nc\r\nd\r\nE"
	got, ok := Merge([]byte(base), []byte(ours), []byte(theirs))
	if !ok || string(got) != "A\r\nb\r\nc\r\nd\r\nE" {
		t.Fatalf("%v %q", ok, got)
	}

	got, ok = Merge([]byte(base), []byte(ours), []byte(base+"\r\n"))
	if !ok || string(got) != ours+"\r\n" {
		t.Fatalf("final newline: %v %q", ok, got)
	}
}

func TestMergeEmpty(t *testing.T) {
	if got, ok := Merge(nil, []byte("x\n"), nil); !ok || string(got) != "x\n" {
		t.Fatal(ok, got)
	}
	if _, ok := Merge(nil, []byte("x\n"), []byte("y\n")); ok {
		t.Fatal("two creates merged")
	}
	if got, ok := Merge([]byte("x\n"), []byte{}, []byte("x\n")); !ok || len(got) != 0 {
		t.Fatal(ok, got)
	}
}

func TestMergeProperties(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"a", "b", "c", "d", "e", "f", ""}
	gen := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = words[r.Intn(len(words))]
		}
		return out
	}
	edit := func(in []string) []string {
		out := append([]string(nil), in...)
		for k := r.Intn(4); k >= 0; k-- {
			i := r.Intn(len(out) + 1)
			switch r.Intn(3) {
			case 0:
				out = append(out[:i], append([]string{words[r.Intn(len(words))]}, out[i:]...)...)
			case 1:
				if i < len(out) {
					out = append(out[:i], out[i+1:]...)
				}
			default:
				if i < len(out) {
					out[i] = "x" + out[i]
				}
			}
		}
		return out
	}
	join := func(s []string) []byte { return []byte(strings.Join(s, "\n")) }
	for range 3000 {
		b := gen(r.Intn(30))
		x, y := edit(b), edit(b)
		B, X, Y := join(b), join(x), join(y)
		if got, ok := Merge(B, X, B); !ok || string(got) != string(X) {
			t.Fatalf("merge(b,x,b) != x")
		}
		if got, ok := Merge(B, B, Y); !ok || string(got) != string(Y) {
			t.Fatalf("merge(b,b,y) != y")
		}
		if got, ok := Merge(B, X, X); !ok || string(got) != string(X) {
			t.Fatalf("merge(b,x,x) != x")
		}
		got, ok := Merge(B, X, Y)
		got2, ok2 := Merge(B, Y, X)
		if ok != ok2 || string(got) != string(got2) {
			t.Fatalf("asymmetric:\nb=%q\nx=%q\ny=%q", B, X, Y)
		}

		ids := map[string]int{}
		toIDs := func(ss []string) []int {
			o := make([]int, len(ss))
			for i, s := range ss {
				if _, ok := ids[s]; !ok {
					ids[s] = len(ids)
				}
				o[i] = ids[s]
			}
			return o
		}
		bi, xi := toIDs(b), toIDs(x)
		hs, _ := diff(bi, xi)
		var rebuilt []int
		pos := 0
		for _, h := range hs {
			rebuilt = append(rebuilt, bi[pos:h.aLo]...)
			rebuilt = append(rebuilt, xi[h.bLo:h.bHi]...)
			pos = h.aHi
		}
		rebuilt = append(rebuilt, bi[pos:]...)
		if !equalInts(rebuilt, xi) {
			t.Fatalf("diff does not rebuild target: %v -> %v", b, x)
		}
	}
}

func TestMergeTooDifferent(t *testing.T) {
	var a, b, c strings.Builder
	for i := range 3 * MaxEdits {
		a.WriteString("base line\n")
		b.WriteString("ours " + string(rune('a'+i%26)) + "\n")
		c.WriteString("base line\n")
	}
	c.WriteString("tail\n")
	if _, ok := Merge([]byte(a.String()), []byte(b.String()), []byte(c.String())); ok {
		t.Fatal("expected give-up")
	}
}

func FuzzMerge(f *testing.F) {
	f.Add([]byte("a\nb\nc\n"), []byte("a\nB\nc\n"), []byte("a\nb\nC\n"))
	f.Fuzz(func(t *testing.T, b, x, y []byte) {
		got, ok := Merge(b, x, y)
		if ok {
			if g2, ok2 := Merge(b, y, x); !ok2 || string(g2) != string(got) {
				t.Fatal("asymmetric")
			}
		}
	})
}
