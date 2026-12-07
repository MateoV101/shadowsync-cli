package scope

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"regexp"
	"strings"
)

type Verdict int

const (
	NoScope Verdict = iota
	In
	Out
	Unlisted
	Partial
)

type entry struct {
	raw      string
	lo, hi   uint32
	isIP     bool
	host     string
	wildcard bool
}

type Scope struct {
	InRaw, OutRaw []string
	in, out       []entry
}

func (s *Scope) Set() bool { return s != nil && len(s.in) > 0 }

func (s *Scope) hasIPEntries() bool {
	for _, e := range s.in {
		if e.isIP {
			return true
		}
	}
	return false
}

func Load(path string) (*Scope, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Scope{}, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(b), nil
}

func Parse(b []byte) *Scope {
	s := &Scope{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	line, inFM := 0, false
	var cur *[]string
	for sc.Scan() && line < 2000 {
		t := sc.Text()
		line++
		trim := strings.TrimSpace(t)
		if line == 1 {
			if trim != "---" {
				return s
			}
			inFM = true
			continue
		}
		if !inFM {
			break
		}
		if trim == "---" {
			break
		}
		if strings.HasPrefix(trim, "- ") || trim == "-" {
			if cur != nil {
				*cur = append(*cur, splitItems(strings.TrimPrefix(trim, "-"))...)
			}
			continue
		}
		cur = nil
		k, v, ok := strings.Cut(t, ":")
		if !ok || strings.HasPrefix(t, " ") || strings.HasPrefix(t, "\t") {
			continue
		}
		var dst *[]string
		switch strings.TrimSpace(k) {
		case "in_scope":
			dst = &s.InRaw
		case "out_of_scope":
			dst = &s.OutRaw
		default:
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			cur = dst
			continue
		}
		*dst = append(*dst, splitItems(strings.Trim(v, "[]"))...)
	}
	for _, r := range s.InRaw {
		if e, ok := parseEntry(r); ok {
			s.in = append(s.in, e)
		}
	}
	for _, r := range s.OutRaw {
		if e, ok := parseEntry(r); ok {
			s.out = append(s.out, e)
		}
	}
	return s
}

func splitItems(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		p = strings.TrimSpace(p)
		if i := strings.Index(p, " #"); i >= 0 {
			p = strings.TrimSpace(p[:i])
		}
		p = strings.Trim(p, `"'`)
		if p != "" && !strings.HasPrefix(p, "<") {
			out = append(out, p)
		}
	}
	return out
}

func ip4(s string) (uint32, bool) {
	ip := net.ParseIP(strings.TrimSpace(s)).To4()
	if ip == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(ip), true
}

func ipRange(s string) (lo, hi uint32, ok bool) {
	if a, ok := ip4(s); ok {
		return a, a, true
	}
	if _, n, err := net.ParseCIDR(s); err == nil {
		if n.IP.To4() == nil {
			return 0, 0, false
		}
		lo = binary.BigEndian.Uint32(n.IP.To4())
		ones, _ := n.Mask.Size()
		return lo, lo | (^uint32(0) >> ones), true
	}
	if a, b, found := strings.Cut(s, "-"); found {
		lo, ok1 := ip4(a)
		if !ok1 {
			return 0, 0, false
		}
		if h, ok := ip4(b); ok {
			return lo, h, h >= lo
		}

		var last uint32
		for _, r := range b {
			if r < '0' || r > '9' {
				return 0, 0, false
			}
			last = last*10 + uint32(r-'0')
		}
		if b == "" || last > 255 {
			return 0, 0, false
		}
		h := lo&0xFFFFFF00 | last
		return lo, h, h >= lo
	}
	return 0, 0, false
}

func parseEntry(r string) (entry, bool) {
	r = strings.ToLower(strings.TrimSpace(r))
	if lo, hi, ok := ipRange(r); ok {
		return entry{raw: r, lo: lo, hi: hi, isIP: true}, true
	}
	h := strings.TrimSuffix(r, ".")
	wild := strings.HasPrefix(h, "*.")
	if wild {
		h = h[2:]
	}
	if !reHost.MatchString(h) {
		return entry{}, false
	}
	if wild {
		return entry{raw: r, host: "." + h, wildcard: true}, true
	}
	return entry{raw: r, host: h}, true
}

var reHost = regexp.MustCompile(`^(?:[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func (e entry) matchHost(h string) bool {
	if e.isIP {
		return false
	}
	if e.wildcard {
		return strings.HasSuffix(h, e.host)
	}
	return h == e.host
}

func (s *Scope) Check(target string) (Verdict, string) {
	if s == nil || (len(s.in) == 0 && len(s.out) == 0) {
		return NoScope, ""
	}
	t := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(target), "."))
	if lo, hi, ok := ipRange(t); ok {
		var partial string
		for _, e := range s.out {
			if e.isIP && lo >= e.lo && hi <= e.hi {
				return Out, "matches out_of_scope " + e.raw
			}
			if e.isIP && lo <= e.hi && hi >= e.lo && partial == "" {
				partial = e.raw
			}
		}
		for _, e := range s.in {
			if e.isIP && lo >= e.lo && hi <= e.hi {
				if partial != "" {
					return Partial, "range includes excluded " + partial
				}
				return In, e.raw
			}
		}
		if s.hasIPEntries() {
			return Out, "outside every in_scope range"
		}
		return Unlisted, "no IP ranges in scope"
	}
	for _, e := range s.out {
		if e.matchHost(t) {
			return Out, "matches out_of_scope " + e.raw
		}
	}
	for _, e := range s.in {
		if e.matchHost(t) {
			return In, e.raw
		}
	}
	return Unlisted, "hostname not listed in scope"
}
