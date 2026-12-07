package scope

import "testing"

const doc = `---
type: scope
in_scope: [10.10.20.0/24, "app.acme.example", '*.dev.acme.example', 198.51.100.10-20]
out_of_scope:
  - 10.10.20.1        # the firewall
  - "vpn.acme.example"
  - 10.10.20.128/25
updated: 2026-11-18
---
# Scope
in_scope: [8.8.8.8]   <- body text must be ignored
`

func TestCheck(t *testing.T) {
	s := Parse([]byte(doc))
	if !s.Set() || len(s.InRaw) != 4 || len(s.OutRaw) != 3 {
		t.Fatalf("parsed in=%v out=%v", s.InRaw, s.OutRaw)
	}
	cases := map[string]Verdict{
		"10.10.20.15":        In,
		"10.10.20.1":         Out,
		"10.10.20.200":       Out,
		"10.10.20.0/24":      Partial,
		"10.10.20.0/26":      Partial,
		"10.10.20.128/26":    Out,
		"10.10.20.64/26":     In,
		"10.10.21.5":         Out,
		"8.8.8.8":            Out,
		"198.51.100.15":      In,
		"198.51.100.10-20":   In,
		"198.51.100.10-30":   Out,
		"app.acme.example":   In,
		"APP.acme.example.":  In,
		"x.dev.acme.example": In,
		"dev.acme.example":   Unlisted,
		"vpn.acme.example":   Out,
		"www.example.org":    Unlisted,
	}
	for target, want := range cases {
		if got, why := s.Check(target); got != want {
			t.Errorf("Check(%q) = %v (%s), want %v", target, got, why, want)
		}
	}
}

func TestUnsetAndTemplate(t *testing.T) {
	for _, d := range []string{
		"", "# no frontmatter\nin_scope: [10.0.0.0/8]\n",
		"---\nin_scope: []\nout_of_scope: []\n---\n",
		"---\nin_scope:\n  - <ip/range/host>\nout_of_scope: [\"<excluded>\"]\n---\n",
	} {
		s := Parse([]byte(d))
		if s.Set() {
			t.Errorf("%q should be unset: %v", d, s.InRaw)
		}
		if v, _ := s.Check("10.0.0.1"); v != NoScope {
			t.Errorf("%q: verdict %v", d, v)
		}
	}

	s := Parse([]byte("---\nout_of_scope: [10.0.0.1]\n---\n"))
	if v, _ := s.Check("10.0.0.1"); v != Out {
		t.Errorf("explicit out: %v", v)
	}
	if v, _ := s.Check("10.0.0.2"); v != Unlisted {
		t.Errorf("no in ranges: %v", v)
	}
}

func TestHostileInput(t *testing.T) {
	junk := "---\nin_scope: [" + string(make([]byte, 1000)) + ", 10.0.0.0/33, 300.1.1.1, a b, http://x, 10.0.0.9-3, 10.0.0.1-999]\nout_of_scope:\n- \n-\n---\n"
	s := Parse([]byte(junk))
	if s.Set() {
		t.Fatalf("junk produced entries: %+v", s.in)
	}
}
