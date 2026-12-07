package merge3

import (
	"bytes"
	"sort"
)

const MaxEdits = 2000

type hunk struct{ aLo, aHi, bLo, bHi int }

func Merge(base, ours, theirs []byte) ([]byte, bool) {
	if bytes.Equal(ours, theirs) {
		return append([]byte(nil), ours...), true
	}
	if bytes.Equal(base, ours) {
		return append([]byte(nil), theirs...), true
	}
	if bytes.Equal(base, theirs) {
		return append([]byte(nil), ours...), true
	}
	ids := map[string]int{}
	intern := func(b []byte) ([]int, [][]byte) {
		lines := splitLines(b)
		out := make([]int, len(lines))
		for i, l := range lines {
			id, ok := ids[string(l)]
			if !ok {
				id = len(ids)
				ids[string(l)] = id
			}
			out[i] = id
		}
		return out, lines
	}
	b, bl := intern(base)
	o, ol := intern(ours)
	t, tl := intern(theirs)
	ho, ok := diff(b, o)
	if !ok {
		return nil, false
	}
	ht, ok := diff(b, t)
	if !ok {
		return nil, false
	}

	type sided struct {
		hunk
		side int
	}
	all := make([]sided, 0, len(ho)+len(ht))
	for _, h := range ho {
		all = append(all, sided{h, 0})
	}
	for _, h := range ht {
		all = append(all, sided{h, 1})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].aLo < all[j].aLo })

	var out []byte
	emit := func(lines [][]byte) {
		for _, l := range lines {
			out = append(out, l...)
		}
	}
	pos := 0
	for i := 0; i < len(all); {
		lo, hi := all[i].aLo, all[i].aHi
		j := i + 1

		for j < len(all) && all[j].aLo <= hi {
			hi = max(hi, all[j].aHi)
			j++
		}
		var first, last [2]*hunk
		for k := i; k < j; k++ {
			h := &all[k].hunk
			s := all[k].side
			if first[s] == nil {
				first[s] = h
			}
			last[s] = h
		}
		span := func(s int) (int, int) {
			if first[s] == nil {
				return -1, -1
			}
			return first[s].bLo - (first[s].aLo - lo), last[s].bHi + (hi - last[s].aHi)
		}
		emit(bl[pos:lo])
		oLo, oHi := span(0)
		tLo, tHi := span(1)
		switch {
		case oLo < 0:
			emit(tl[tLo:tHi])
		case tLo < 0:
			emit(ol[oLo:oHi])
		case equalInts(o[oLo:oHi], t[tLo:tHi]):
			emit(ol[oLo:oHi])
		default:
			return nil, false
		}
		pos = hi
		i = j
	}
	emit(bl[pos:])
	if out == nil {
		out = []byte{}
	}
	return out, true
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			out = append(out, b)
			break
		}
		out = append(out, b[:i+1])
		b = b[i+1:]
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func diff(a, b []int) ([]hunk, bool) {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	A, B := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, m := len(A), len(B)
	switch {
	case n == 0 && m == 0:
		return nil, true
	case n == 0 || m == 0:
		return []hunk{{pre, pre + n, pre, pre + m}}, true
	}

	maxD := n + m
	off := maxD + 1
	v := make([]int, 2*maxD+3)
	var trace [][]int
	found := false
	for d := 0; d <= maxD && !found; d++ {
		if d > MaxEdits {
			return nil, false
		}
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && A[x] == B[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = true
				break
			}
		}
		snap := make([]int, 2*d+1)
		copy(snap, v[off-d:off+d+1])
		trace = append(trace, snap)
	}

	type pair struct{ x, y int }
	var matches []pair
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d-1]
		get := func(k int) int { return prev[k+d-1] }
		k := x - y
		var pk int
		if k == -d || (k != d && get(k-1) < get(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := get(pk)
		py := px - pk
		mx, my := px, py+1
		if pk == k-1 {
			mx, my = px+1, py
		}
		for x > mx && y > my {
			x--
			y--
			matches = append(matches, pair{x, y})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		x--
		y--
		matches = append(matches, pair{x, y})
	}

	var hs []hunk
	pa, pb := 0, 0
	for i := len(matches) - 1; i >= 0; i-- {
		mt := matches[i]
		if mt.x > pa || mt.y > pb {
			hs = append(hs, hunk{pre + pa, pre + mt.x, pre + pb, pre + mt.y})
		}
		pa, pb = mt.x+1, mt.y+1
	}
	if pa < n || pb < m {
		hs = append(hs, hunk{pre + pa, pre + n, pre + pb, pre + m})
	}
	return hs, true
}
