package team

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/agentlog"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

var indexMax = 200000

var reConflict = regexp.MustCompile(`\.conflict-[^/]*-\d{8}-\d{6}(\.[^./]*)?$`)

type index struct {
	files     map[string]bool
	byPath    map[string][]string
	byName    map[string][]string
	truncated bool
}

func (vc *vaultCtx) index() *index {
	ix := &index{files: map[string]bool{}, byPath: map[string][]string{}, byName: map[string][]string{}}
	start := time.Now()
	_ = fs.WalkDir(vc.r.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fs.SkipDir
		case p == ".":
			return nil
		case !safePath(p) || blocked(p) || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			return nil
		case len(ix.files) >= indexMax || time.Since(start) > walkMaxTime:
			ix.truncated = true
			return fs.SkipAll
		}
		ix.files[p] = true
		lp := strings.ToLower(p)
		ix.byPath[lp] = append(ix.byPath[lp], p)
		base := strings.ToLower(path.Base(p))
		ix.byName[base] = append(ix.byName[base], p)
		if stem, ok := strings.CutSuffix(base, ".md"); ok && stem != "" {
			ix.byName[stem] = append(ix.byName[stem], p)
		}
		return nil
	})
	return ix
}

func (ix *index) resolve(l string) (string, string) {
	l = strings.TrimPrefix(strings.TrimSpace(l), "/")
	if strings.Contains(l, "/") {
		for _, c := range []string{l, l + ".md"} {
			if ix.files[c] {
				return c, ""
			}
		}
		for _, c := range []string{l, l + ".md"} {
			switch m := ix.byPath[strings.ToLower(c)]; len(m) {
			case 0:
			case 1:
				return m[0], ""
			default:
				return "", fmt.Sprintf("is ambiguous: %d files differ only in case", len(m))
			}
		}
		if c, err := pathnorm.Clean(l); err == nil && (blocked(c) || !safePath(c)) {
			return "", "is off limits"
		}
		return "", "doesn't resolve"
	}
	switch m := ix.byName[strings.ToLower(l)]; len(m) {
	case 1:
		return m[0], ""
	case 0:
		return "", "doesn't resolve"
	default:
		return "", fmt.Sprintf("is ambiguous: %d files are named %s", len(m), l)
	}
}

func (vc *vaultCtx) notes(keep func(p string, b []byte) bool) (map[string]*note, bool) {
	out := map[string]*note{}
	var mu sync.Mutex
	truncated := vc.eachText(".", false, true, func(p string, b []byte) {
		if keep != nil && !keep(p, b) {
			return
		}
		n := parse(string(b))
		n.lines = nil
		mu.Lock()
		out[p] = n
		mu.Unlock()
	})
	return out, truncated
}

func (vc *vaultCtx) backlinks(p string) ([]string, bool) {
	ix := vc.index()
	stem := []byte(strings.TrimSuffix(path.Base(p), ".md"))
	ns, truncated := vc.notes(func(q string, b []byte) bool { return q != p && bytes.Contains(b, stem) })
	out := []string{}
	for q, n := range ns {
		if slices.ContainsFunc(n.links, func(l link) bool { t, _ := ix.resolve(l.to); return t == p }) {
			out = append(out, q)
		}
	}
	sort.Strings(out)
	if len(out) > backlinksMax {
		return out[:backlinksMax], true
	}
	return out, truncated || ix.truncated
}

type node struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Type  string `json:"type,omitempty"`
	Trust string `json:"trust"`
	Hops  int    `json:"hops"`
}

type edge struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Property  string `json:"property"`
	Direction string `json:"direction"`
}

func vaultNeighbors(vc *vaultCtx, a neighborArgs) (any, error) {
	p, err := vc.gate(a.Path, false)
	if err != nil {
		return nil, err
	}
	hops, limit := cmp.Or(a.Hops, 1), min(cmp.Or(a.Limit, 50), 200)
	if hops < 1 || hops > 2 || limit < 1 {
		return nil, toolErr("hops is 1 or 2, and limit at least 1")
	}
	ix := vc.index()
	if !ix.files[p] {
		return nil, toolErr(p + " doesn't exist")
	}
	ns, truncated := vc.notes(nil)
	truncated = truncated || ix.truncated
	out, in := map[string][]edge{}, map[string][]edge{}
	for q, n := range ns {
		for _, l := range n.links {
			t, why := ix.resolve(l.to)
			if why != "" || t == q {
				continue
			}
			e := edge{From: q, To: t, Property: cmp.Or(clean(l.prop, 60), "body")}
			out[q], in[t] = append(out[q], e), append(in[t], e)
		}
	}
	byKey := func(es []edge) {
		sort.Slice(es, func(i, j int) bool { return es[i].From+es[i].To+es[i].Property < es[j].From+es[j].To+es[j].Property })
	}
	dist := map[string]int{p: 0}
	order, frontier := []string{p}, []string{p}
	edges, seen := []edge{}, map[edge]bool{}
	for h := 1; h <= hops; h++ {
		var next []string
		for _, x := range frontier {
			byKey(out[x])
			byKey(in[x])
			for _, side := range []struct {
				dir   string
				edges []edge
			}{{"out", out[x]}, {"in", in[x]}} {
				for _, e := range side.edges {
					other := e.To
					if side.dir == "in" {
						other = e.From
					}
					if _, ok := dist[other]; !ok {
						if len(order) >= limit {
							truncated = true
							continue
						}
						dist[other] = h
						order, next = append(order, other), append(next, other)
					}
					if !seen[e] {
						if len(edges) >= outMax {
							truncated = true
							continue
						}
						seen[e] = true
						e.Direction = side.dir
						edges = append(edges, e)
					}
				}
			}
		}
		frontier = next
	}
	nodes := []node{}
	for _, q := range order {
		nd := node{Path: q, Title: clean(path.Base(q), 120), Trust: vc.trust(q), Hops: dist[q]}
		if n := ns[q]; n != nil {
			nd.Title = n.title(q)
			if f := n.field("type"); f != nil {
				nd.Type = clean(f.val, 40)
			}
		}
		nodes = append(nodes, nd)
	}
	return map[string]any{"path": p, "nodes": nodes, "edges": edges, "truncated": truncated, "notice": noteNotice}, nil
}

type Issue struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail"`
}

type CheckReport struct {
	Notes     int     `json:"notes"`
	Issues    []Issue `json:"issues"`
	Truncated bool    `json:"truncated"`
}

var IssueKinds = []struct{ Kind, Title string }{
	{"frontmatter", "Missing frontmatter"},
	{"relation", "Relation properties that don't resolve"},
	{"evidence", "Findings and credentials with no evidence"},
	{"link", "Dangling wikilinks"},
	{"duplicate", "Duplicate host pages"},
	{"conflict", "Conflict copies"},
	{"raw-name", "Raw files team_status can't read"},
}

var requiredFM = map[string][]string{
	"asset":      {"kind", "owner", "created"},
	"finding":    {"owner", "created", "severity", "state"},
	"credential": {"owner", "created", "account", "cred_type"},
	"context":    {"owner", "created", "source", "fetched"},
	"status":     {"owner", "updated", "task", "state"},
	"session":    {"owner", "created", "agent"},
	"leads":      {"owner", "created"},
	"cleanup":    {"owner", "created"},
}

func rawNameProblem(f string) string {
	s := strings.Split(f, "/")
	switch {
	case !rawDir(f) || (len(s) > 4 && (strings.EqualFold(s[4], "log") || strings.HasPrefix(s[4], "."))):
		return ""
	case len(s) != 6:
		return "not in collected/raw/<tool>/"
	case strings.HasPrefix(s[5], "."):
		return ""
	}
	if ts, _ := agentlog.ParseOutputName(agentlog.OutputStem(s[5])); ts.IsZero() {
		return "name doesn't start with a YYYYMMDDTHHMMSSZ time"
	}
	return ""
}

func vaultCheck(vc *vaultCtx, _ noArgs) (any, error) {
	rep := vc.check()
	if len(rep.Issues) > issuesMax {
		rep.Issues, rep.Truncated = rep.Issues[:issuesMax], true
	}
	issues := make([]map[string]any, len(rep.Issues))
	for i, x := range rep.Issues {
		issues[i] = map[string]any{"kind": x.Kind, "path": x.Path, "detail": clean(x.Detail, 500), "trust": vc.trust(x.Path)}
	}
	return map[string]any{"notes": rep.Notes, "issues": issues, "truncated": rep.Truncated, "notice": noteNotice}, nil
}

func Check(root string) (CheckReport, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return CheckReport{}, err
	}
	defer r.Close()
	return (&vaultCtx{r: r, src: Source{Root: root}}).check(), nil
}

func (vc *vaultCtx) check() CheckReport {
	ix := vc.index()
	ns, truncated := vc.notes(nil)
	rep := CheckReport{Notes: len(ns), Issues: []Issue{}, Truncated: truncated || ix.truncated}
	add := func(kind, p, detail string) { rep.Issues = append(rep.Issues, Issue{kind, p, detail}) }
	val := func(n *note, k string) []string {
		f := n.field(k)
		if f == nil {
			return nil
		}
		if v := f.values(); v != nil {
			return v
		}
		if f.val == "" {
			return nil
		}
		return []string{f.val}
	}
	names, ips := map[string][]string{}, map[string][]string{}
	for p, n := range ns {
		if reConflict.MatchString(path.Base(p)) {
			continue
		}
		typ := ""
		if v := val(n, "type"); len(v) > 0 {
			typ = v[0]
		}
		if typ == "" && strings.HasPrefix(p, "facts/") {
			add("frontmatter", p, "no type")
		}
		var missing []string
		for _, k := range requiredFM[typ] {
			if len(val(n, k)) == 0 {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			add("frontmatter", p, clean(typ, 40)+" without "+strings.Join(missing, ", "))
		}
		if (typ == "finding" || typ == "credential") && !slices.ContainsFunc(n.links, func(l link) bool { return l.prop == "evidence" }) {
			add("evidence", p, typ+" with no evidence property")
		}
		for _, l := range n.links {
			if _, why := ix.resolve(l.to); why != "" {
				kind, what := "link", ""
				if l.prop != "" {
					kind, what = "relation", clean(l.prop, 60)+": "
				}
				add(kind, p, what+"[["+clean(l.to, 200)+"]] "+why)
			}
		}
		if strings.HasPrefix(p, "facts/assets/hosts/") {
			for _, ip := range val(n, "ip") {
				ips[ip] = append(ips[ip], p)
			}
			for _, k := range []string{"aliases", "hostname"} {
				for _, v := range val(n, k) {
					names[strings.ToLower(v)] = append(names[strings.ToLower(v)], p)
				}
			}
		}
	}
	for ip, ps := range ips {
		sort.Strings(ps)
		if len(ps) > 1 {
			add("duplicate", ps[0], "ip "+clean(ip, 60)+" is also on "+strings.Join(ps[1:], ", "))
		}
	}
	for f := range ix.files {
		if strings.HasPrefix(f, "facts/assets/hosts/") {
			own := []string{strings.TrimSuffix(path.Base(f), ".md")}
			if n := ns[f]; n != nil {
				own = append(own, val(n, "hostname")...)
			}
			for _, name := range own {
				var others []string
				for _, q := range names[strings.ToLower(name)] {
					if q != f && !slices.Contains(others, q) {
						others = append(others, q)
					}
				}
				if len(others) > 0 {
					sort.Strings(others)
					add("duplicate", f, clean(name, 120)+" is also named in the aliases or hostname of "+strings.Join(others, ", "))
				}
			}
		}
		if reConflict.MatchString(path.Base(f)) {
			add("conflict", f, "conflict copy: merge it into the page, then delete it")
		}
		if why := rawNameProblem(f); why != "" {
			add("raw-name", f, why)
		}
	}
	rank := func(k string) int {
		return slices.IndexFunc(IssueKinds, func(x struct{ Kind, Title string }) bool { return x.Kind == k })
	}
	sort.Slice(rep.Issues, func(i, j int) bool {
		a, b := rep.Issues[i], rep.Issues[j]
		if a.Kind != b.Kind {
			return rank(a.Kind) < rank(b.Kind)
		}
		return a.Path+a.Detail < b.Path+b.Detail
	})
	return rep
}
