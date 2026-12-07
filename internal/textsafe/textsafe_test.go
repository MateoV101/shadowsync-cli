package textsafe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHidden(t *testing.T) {
	for _, r := range []rune{0x202E, 0x2066, 0x200B, 0x200D, 0xFEFF, 0x00AD, 0x2060, 0x2064, 0xE0001, 0xE0041, 0xE007F,
		0xFE0F, 0xE0100, 0x2028, 0x2029, 0x115F, 0x3164, 0x180E, 0x061C,
		0x034F, 0x17B4, 0x17B5, 0x200C, 0x206A, 0xFE00, 0xFE0E, 0x180B, 0xFFA0, 0x1D173, 0xFFF9, 0xE0080, 0xE0FFF, 0xF0000, 0xE000} {
		if !Hidden(r) {
			t.Errorf("U+%04X should be hidden", r)
		}
	}
	for _, r := range "aZ09 -_/.:\"'é漢🙂‹›" {
		if Hidden(r) {
			t.Errorf("%q should be shown", r)
		}
	}
}

func TestQuoteCapsEscapedLength(t *testing.T) {
	if got := Quote(`say "hi"`, 40); got != `"say \"hi\""` {
		t.Fatalf("short text changed: %s", got)
	}

	in := strings.Repeat(string(rune(0x10FFFE)), 120)
	got := Quote(in, 50)
	if n := utf8.RuneCountInString(got); n > 50 || !strings.HasSuffix(got, `…"`) {
		t.Fatalf("Quote = %d runes: %s", n, got)
	}
}
