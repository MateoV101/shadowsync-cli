package textsafe

import (
	"strconv"
	"unicode"
	"unicode/utf8"
)

func Hidden(r rune) bool {
	switch {
	case r == utf8.RuneError,
		r == 0x2028, r == 0x2029,
		r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0,
		r == 0x180E,
		r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return unicode.In(r, unicode.Cf, unicode.Co, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

func Quote(s string, n int) string {
	q := strconv.Quote(s)
	if utf8.RuneCountInString(q) <= n {
		return q
	}
	rs := []rune(s)
	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if utf8.RuneCountInString(strconv.Quote(string(rs[:mid])+"…")) <= n {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return strconv.Quote(string(rs[:lo]) + "…")
}
