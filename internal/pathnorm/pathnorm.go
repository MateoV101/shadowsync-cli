package pathnorm

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	MaxPathLen    = 1024
	MaxSegmentLen = 255
	MaxDepth      = 32
	maxFoldRounds = 8
)

var ErrInvalid = errors.New("invalid path")

var ignoredPrefixes = []string{".obsidian/", ".trash/", ".shadowsync/"}

var ignoredDirs = map[string]bool{
	".claude": true, ".codex": true, ".agents": true, ".gemini": true, ".cursor": true,
	".vscode": true, ".idea": true, ".windsurf": true, ".roo": true, ".continue": true, ".clinerules": true,
	".shadowsync": true, ".obsidian": true, ".git": true, ".hg": true, ".svn": true,
	"not-synced": true,
}
var ignoredFiles = map[string]bool{
	"claude.md": true, "claude.local.md": true, "agents.md": true, "agents.override.md": true,
	".mcp.json": true, "gemini.md": true, ".cursorrules": true, "copilot-instructions.md": true,
	".gitmodules": true, ".windsurfrules": true,
}

var windowsReserved = map[string]bool{"con": true, "prn": true, "aux": true, "nul": true,
	"com1": true, "com2": true, "com3": true, "com4": true, "com5": true, "com6": true, "com7": true, "com8": true, "com9": true,
	"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true, "lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true}

func bidi(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F
}

func invalid(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalid, reason)
}

func Clean(p string) (string, error) {
	if p == "" {
		return "", invalid("empty")
	}
	if !utf8.ValidString(p) {
		return "", invalid("not valid UTF-8")
	}
	p = norm.NFC.String(p)
	if len(p) > MaxPathLen {
		return "", invalid("too long")
	}
	if strings.HasPrefix(p, "/") {
		return "", invalid("absolute path")
	}
	if strings.ContainsRune(p, '\\') {
		return "", invalid("backslash")
	}
	for _, r := range p {
		if r == 0 || unicode.IsControl(r) {
			return "", invalid("control character")
		}
		if bidi(r) {
			return "", invalid("text-direction control character")
		}
	}
	segs := strings.Split(p, "/")
	if len(segs) > MaxDepth {
		return "", invalid(fmt.Sprintf("more than %d levels deep", MaxDepth))
	}
	for _, seg := range segs {
		switch {
		case seg == "":
			return "", invalid("empty segment")
		case seg == "." || seg == "..":
			return "", invalid("dot segment")
		case len(seg) > MaxSegmentLen:
			return "", invalid("segment too long")
		case strings.TrimRight(seg, ". ") != seg:

			return "", invalid("trailing dot or space in segment")
		case strings.ContainsAny(seg, ":<>\"|?*"):

			return "", invalid("character not allowed in Windows file names")
		case windowsReserved[strings.ToLower(strings.SplitN(seg, ".", 2)[0])]:
			return "", invalid("reserved Windows device name")
		}
	}
	return p, nil
}

func Fold(cleaned string) string {
	f := cleaned
	for range maxFoldRounds {
		next := norm.NFC.String(strings.Map(foldRune, cases.Fold().String(f)))
		if next == f {
			break
		}
		f = next
	}
	return f
}

func foldRune(r rune) rune {
	if ignorable(r) {
		return -1
	}
	return unicode.ToLower(unicode.ToUpper(r))
}

func ignorable(r rune) bool {
	switch {
	case r == 0x00AD, r == 0x034F, r == 0x061C, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFEFF, r == 0xFFA0:
		return true
	case r >= 0x180B && r <= 0x180F, r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2060 && r <= 0x206F:
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xFFF0 && r <= 0xFFF8, r >= 0x1BCA0 && r <= 0x1BCA3, r >= 0x1D173 && r <= 0x1D17A, r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return false
}

func shortName(seg string) bool {
	stem, ext, _ := strings.Cut(seg, ".")
	if len(stem) > 8 || len(ext) > 3 || strings.Contains(ext, ".") {
		return false
	}
	i := strings.LastIndexByte(stem, '~')
	if i < 0 || i == len(stem)-1 {
		return false
	}
	for _, c := range stem[i+1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func Ignored(cleaned string) bool {
	f := Fold(cleaned)
	for _, pre := range ignoredPrefixes {
		if strings.HasPrefix(f+"/", pre) {
			return true
		}
	}
	segs := strings.Split(f, "/")
	for _, s := range segs {
		if shortName(s) {
			return true
		}
	}
	for _, s := range segs[:len(segs)-1] {
		if ignoredDirs[s] {
			return true
		}
	}
	last := segs[len(segs)-1]
	return ignoredDirs[last] || ignoredFiles[last]
}

var validName = func(s string, maxLen int) bool {
	if s == "" || len(s) > maxLen {
		return false
	}
	for i, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r == '-' && i > 0) || (r == '_' && i > 0)
		if !ok {
			return false
		}
	}
	return true
}

func ValidOperator(s string) bool { return validName(s, 32) }

func ValidEngagement(s string) bool { return validName(s, 64) }
