package team

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/MateoV101/shadowsync-cli/internal/filelock"
)

var (
	missLogMax int64 = 1 << 20
	reCond           = regexp.MustCompile(`^\s*([^<>=]+?)\s*(>=|<=|>|<|=)\s*(.*?)\s*$`)
	sevRank          = map[string]int{"info": 1, "low": 2, "medium": 3, "high": 4, "critical": 5}
)

const (
	missLog = ".shadowsync/search-misses.jsonl"
	bm25K1  = 1.2
	bm25B   = 0.75
)

func tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

type field struct {
	toks []string
	w    float64
}

func tf(phrase []string, fields []field) float64 {
	n := 0.0
	for _, f := range fields {
		for i := 0; i+len(phrase) <= len(f.toks); i++ {
			if f.toks[i] == phrase[0] && slices.Equal(f.toks[i:i+len(phrase)], phrase) {
				n += f.w
			}
		}
	}
	return n
}

type cond struct{ k, op, v string }

func compareVals(a, b string) (int, bool) {
	if x, y := sevRank[strings.ToLower(a)], sevRank[strings.ToLower(b)]; x > 0 && y > 0 {
		return cmp.Compare(x, y), true
	}
	if x, y := parseTime(a), parseTime(b); !x.IsZero() && !y.IsZero() {
		return x.Compare(y), true
	}
	return 0, false
}

func (n *note) match(c cond) bool {
	if c.op == "=" {
		return n.has(c.k, c.v)
	}
	f := n.field(c.k)
	if f == nil {
		return false
	}
	d, ok := compareVals(f.val, c.v)
	switch {
	case !ok:
		return false
	case c.op == ">":
		return d > 0
	case c.op == ">=":
		return d >= 0
	case c.op == "<":
		return d < 0
	}
	return d <= 0
}

func (n *note) fmText(keys ...string) (in, rest string) {
	var a, b []string
	for _, f := range n.fm {
		v := append([]string{f.val}, f.list...)
		if slices.Contains(keys, f.key) {
			a = append(a, v...)
		} else {
			b = append(b, v...)
		}
	}
	return strings.Join(a, " "), strings.Join(b, " ")
}

func bodyText(n *note) string {
	r := n.redacted("")
	return r[min(n.bodyOff, len(r)):]
}

type hit struct {
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Trust     string    `json:"trust"`
	Score     float64   `json:"score"`
	MatchedBy string    `json:"matched_by,omitempty"`
	Type      string    `json:"type,omitempty"`
	Updated   time.Time `json:"updated,omitzero"`
	Snippet   string    `json:"snippet"`
	body      string
	from      int
	tf        [][2]float64
	size      int
}

const (
	altMax     = 8
	altWords   = 8
	queryBonus = 1.1
	allBonus   = 2.0
	metaWeight = 10.0
	fmWeight   = 3.0
	matchedByQ = "query"
)

type query struct {
	cs        [][]string
	words     []string
	phrasings [][]int
	inQuery   map[int]bool
	alts      []string
	all       bool
}

func parseQuery(a searchArgs) (*query, error) {
	switch {
	case a.Match != "" && a.Match != "any" && a.Match != "all":
		return nil, toolErr("match is any or all")
	case len(a.Alternatives) > altMax:
		return nil, toolErr(fmt.Sprintf("at most %d alternatives", altMax))
	case len(a.Alternatives) > 0 && strings.TrimSpace(a.Query) == "":
		return nil, toolErr("alternatives are other phrasings of query: pass a query too")
	}
	q := &query{inQuery: map[int]bool{}, alts: a.Alternatives, all: a.Match == "all"}
	for i, text := range append([]string{a.Query}, a.Alternatives...) {
		ws := strings.Fields(text)
		if i > 0 && len(ws) > altWords {
			return nil, toolErr(fmt.Sprintf("an alternative is at most %d words: %s", altWords, quote(clean(text, 80))))
		}
		var ph []int
		for _, w := range ws {
			t := tokens(w)
			if len(t) == 0 {
				continue
			}
			j := slices.IndexFunc(q.cs, func(c []string) bool { return slices.Equal(c, t) })
			if j < 0 {
				j, q.cs, q.words = len(q.cs), append(q.cs, t), append(q.words, strings.ToLower(w))
			}
			if i == 0 {
				q.inQuery[j] = true
			}
			if !slices.Contains(ph, j) {
				ph = append(ph, j)
			}
		}
		q.phrasings = append(q.phrasings, ph)
	}
	return q, nil
}

func (q *query) matches(tf [][2]float64) bool {
	for _, ph := range q.phrasings {
		n := 0
		for _, j := range ph {
			if tf[j] != [2]float64{} {
				n++
			}
		}
		if n > 0 && (!q.all || n == len(ph)) {
			return true
		}
	}
	return false
}

func (q *query) score(hits []hit, df []int, docs int, avg float64) {
	for i := range hits {
		h := &hits[i]
		term := make([]float64, len(q.cs))
		for j, x := range h.tf {
			if x == [2]float64{} {
				continue
			}
			w := x[0] + x[1]/(1-bm25B+bm25B*float64(h.size)/avg)
			term[j] = math.Log(1+(float64(docs-df[j])+0.5)/(float64(df[j])+0.5)) * w * (bm25K1 + 1) / (w + bm25K1)
			if q.inQuery[j] {
				term[j] *= queryBonus
			}
		}
		for k, ph := range q.phrasings {
			s, matched := 0.0, 0
			for _, j := range ph {
				if term[j] > 0 {
					s, matched = s+term[j], matched+1
				}
			}
			if matched == 0 || (q.all && matched < len(ph)) {
				continue
			}
			s *= float64(matched) / float64(len(ph))
			if matched == len(ph) {
				s *= allBonus
			}
			if s = math.Round(s*1000) / 1000; s > h.Score || h.MatchedBy == "" {
				h.Score, h.MatchedBy = s, matchedByQ
				if k > 0 {
					h.MatchedBy = clean(q.alts[k-1], 200)
				}
			}
		}
	}
}

func vaultSearch(vc *vaultCtx, a searchArgs) (any, error) {
	under, err := vc.folder(a.Path)
	if err != nil {
		return nil, err
	}
	var conds []cond
	for _, f := range a.Fields {
		m := reCond.FindStringSubmatch(f)
		if m == nil {
			return nil, toolErr("fields are key=value, or key>value, >=, <, <=; got " + quote(clean(f, 80)))
		}
		conds = append(conds, cond{m[1], m[2], m[3]})
	}
	if a.Type != "" {
		conds = append(conds, cond{"type", "=", a.Type})
	}
	tag := strings.TrimPrefix(a.Tag, "#")
	q, err := parseQuery(a)
	if err != nil {
		return nil, err
	}
	cs := q.cs
	hits := []hit{}
	df := make([]int, len(cs))
	docs, total := 0, 0
	var mu sync.Mutex
	truncated := vc.eachText(under, a.IncludeCollected, false, func(p string, b []byte) {
		mu.Lock()
		docs, total = docs+1, total+len(b)
		mu.Unlock()
		lower := strings.ToLower(string(b)) + "\n" + strings.ToLower(p)
		if len(cs) > 0 && !slices.ContainsFunc(cs, func(c []string) bool { return strings.Contains(lower, c[0]) }) {
			return
		}
		n := parse(string(b))
		h := hit{Path: p, Title: n.title(p), from: n.bodyOff, size: len(b), tf: make([][2]float64, len(cs))}
		if len(cs) > 0 {
			aliases, rest := n.fmText("aliases")
			meta := []field{{tokens(h.Title), metaWeight}, {tokens(p), metaWeight}, {tokens(aliases), metaWeight}, {tokens(rest), fmWeight}}
			body := []field{{tokens(bodyText(n)), 1}}
			for i, c := range cs {
				h.tf[i] = [2]float64{tf(c, meta), tf(c, body)}
			}
			mu.Lock()
			for i, x := range h.tf {
				if x != [2]float64{} {
					df[i]++
				}
			}
			mu.Unlock()
			if !q.matches(h.tf) {
				return
			}
		}
		for _, c := range conds {
			if !n.match(c) {
				return
			}
		}
		if tag != "" && !slices.ContainsFunc(n.tags, func(t string) bool { return strings.EqualFold(t, tag) }) {
			return
		}
		h.body = n.redacted(secretOmitted)
		if f := n.field("type"); f != nil {
			h.Type = clean(f.val, 40)
		}
		for _, k := range []string{"updated", "created"} {
			if f := n.field(k); f != nil && h.Updated.IsZero() {
				h.Updated = parseTime(f.val)
			}
		}
		mu.Lock()
		hits = append(hits, h)
		mu.Unlock()
	})
	q.score(hits, df, docs, max(float64(total)/float64(max(docs, 1)), 1))
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if !a.Updated.Equal(b.Updated) {
			return a.Updated.After(b.Updated)
		}
		return a.Path < b.Path
	})
	limit := a.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit = min(limit, 50); len(hits) > limit {
		hits = hits[:limit]
	}
	for i := range hits {
		hits[i].Trust = vc.trust(hits[i].Path)
		hits[i].Snippet = snippet(hits[i].body, hits[i].from, q.words)
	}
	if len(hits) == 0 || truncated {
		vc.logMiss(a, len(hits), truncated)
	}
	return map[string]any{"results": hits, "truncated": truncated, "notice": noteNotice}, nil
}

func (vc *vaultCtx) logMiss(a searchArgs, results int, truncated bool) {
	now := time.Now
	if vc.src.Now != nil {
		now = vc.src.Now
	}
	q, alts := a.Query, a.Alternatives
	a.Query, a.Alternatives, a.Limit = "", nil, 0
	line, _ := json.Marshal(struct {
		TS           string     `json:"ts"`
		Query        string     `json:"query"`
		Alternatives []string   `json:"alternatives,omitempty"`
		Filters      searchArgs `json:"filters"`
		Results      int        `json:"results"`
		Truncated    bool       `json:"truncated"`
	}{now().UTC().Format(time.RFC3339), q, alts, a, results, truncated})
	if vc.r.MkdirAll(path.Dir(missLog), 0o700) != nil {
		return
	}
	f, err := vc.r.OpenFile(osPath(missLog), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n'))
	fi, err := f.Stat()
	f.Close()
	if err != nil || fi.Size() <= missLogMax {
		return
	}
	b, err := vc.r.ReadFile(osPath(missLog))
	if err != nil || int64(len(b)) <= missLogMax {
		return
	}
	b = b[len(b)-int(missLogMax*3/4):]
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		_ = filelock.WriteFileIn(vc.r, osPath(missLog), b[i+1:], 0o600)
	}
}
