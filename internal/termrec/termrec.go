package termrec

import (
	"bytes"
	"encoding/base64"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/MateoV101/shadowsync-cli/internal/textsafe"
)

const oscID = "\x1b]6973;"

const maxMarker = 64 << 10

type Command struct {
	CWD, Cmd   string
	Start, End time.Time
	Exit       int
	Output     []byte
	Truncated  bool
	FullScreen bool
}

type Parser struct {
	out       io.Writer
	prefix    []byte
	max       int
	hold      []byte
	cur       *Command
	altTail   []byte
	OnCommand func(Command)
	Now       func() time.Time
}

func NewParser(out io.Writer, nonce string, maxOut int) *Parser {
	return &Parser{out: out, prefix: []byte(oscID + nonce + ";"), max: maxOut, Now: time.Now}
}

var altOn = [][]byte{[]byte("\x1b[?1049h"), []byte("\x1b[?1047h"), []byte("\x1b[?47h")}

func (p *Parser) Write(b []byte) (int, error) {
	data := b
	if len(p.hold) > 0 {
		data = slices.Concat(p.hold, b)
		p.hold = nil
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, 0x1b)
		if i < 0 {
			if err := p.emit(data); err != nil {
				return len(b), err
			}
			break
		}
		rest := data[i:]
		switch {
		case len(rest) < len(p.prefix) && bytes.HasPrefix(p.prefix, rest):

			if err := p.emit(data[:i]); err != nil {
				return len(b), err
			}
			p.hold = append([]byte(nil), rest...)
			return len(b), nil
		case bytes.HasPrefix(rest, p.prefix):
			end := bytes.IndexByte(rest, 0x07)
			if end < 0 {
				if len(rest) <= maxMarker {
					if err := p.emit(data[:i]); err != nil {
						return len(b), err
					}
					p.hold = append([]byte(nil), rest...)
					return len(b), nil
				}

				if err := p.emit(data[:i+1]); err != nil {
					return len(b), err
				}
				data = data[i+1:]
				continue
			}
			if err := p.emit(data[:i]); err != nil {
				return len(b), err
			}
			p.marker(rest[len(p.prefix):end])
			data = rest[end+1:]
		default:
			if err := p.emit(data[:i+1]); err != nil {
				return len(b), err
			}
			data = data[i+1:]
		}
	}
	return len(b), nil
}

func (p *Parser) emit(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	if c := p.cur; c != nil {
		if !c.FullScreen {
			probe := slices.Concat(p.altTail, b)
			for _, s := range altOn {
				if bytes.Contains(probe, s) {
					c.FullScreen = true
				}
			}
			if len(probe) > 8 {
				probe = probe[len(probe)-8:]
			}
			p.altTail = append(p.altTail[:0], probe...)
		}
		if room := p.max - len(c.Output); room > 0 {
			if len(b) > room {
				c.Output = append(c.Output, b[:room]...)
				c.Truncated = true
			} else {
				c.Output = append(c.Output, b...)
			}
		} else {
			c.Truncated = true
		}
	}
	_, err := p.out.Write(b)
	return err
}

func (p *Parser) marker(m []byte) {
	f := bytes.Split(m, []byte(";"))
	switch {
	case len(f) == 3 && string(f[0]) == "S":
		p.finish(-1)
		cwd, err1 := base64.StdEncoding.DecodeString(string(f[1]))
		cmd, err2 := base64.StdEncoding.DecodeString(string(f[2]))
		if err1 != nil || err2 != nil {
			return
		}
		p.cur = &Command{CWD: string(cwd), Cmd: string(cmd), Start: p.Now()}
		p.altTail = p.altTail[:0]
	case len(f) == 2 && string(f[0]) == "E":
		code, err := strconv.Atoi(string(f[1]))
		if err != nil {
			code = -1
		}
		p.finish(code)
	}
}

func (p *Parser) finish(exit int) {
	c := p.cur
	if c == nil {
		return
	}
	p.cur = nil
	c.Exit, c.End = exit, p.Now()
	if p.OnCommand != nil {
		p.OnCommand(*c)
	}
}

func (p *Parser) Close() error {
	var err error
	if len(p.hold) > 0 {
		h := p.hold
		p.hold = nil
		err = p.emit(h)
	}
	p.finish(-1)
	return err
}

func Clean(b []byte) []byte {
	var out []byte
	var line []byte
	flushLine := func() {

		for len(line) > 0 && line[len(line)-1] == ' ' {
			line = line[:len(line)-1]
		}
		out = append(out, line...)
		line = line[:0]
	}
	cr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == 0x1b && i+1 < len(b):
			i = skipEscape(b, i)
		case c == '\r':
			cr = true
		case c == '\n':
			cr = false
			flushLine()
			out = append(out, '\n')
		case c == '\b':
			if len(line) > 0 {
				line = line[:len(line)-1]
			}
		case c < 0x20 && c != '\t':
		default:
			if cr {
				line = line[:0]
				cr = false
			}
			line = append(line, c)
		}
	}
	flushLine()
	return stripControls(out)
}

func skipEscape(b []byte, i int) int {
	switch b[i+1] {
	case '[':
		for j := i + 2; j < len(b); j++ {
			if b[j] >= 0x40 && b[j] <= 0x7e {
				return j
			}
		}
		return len(b) - 1
	case ']', 'P', '_', '^':
		for j := i + 2; j < len(b); j++ {
			if b[j] == 0x07 {
				return j
			}
			if b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\' {
				return j + 1
			}
		}
		return len(b) - 1
	case '(', ')', '*', '+':
		return min(i+2, len(b)-1)
	}
	return i + 1
}

func stripControls(b []byte) []byte {

	drop := func(r rune) bool { return Unsafe(r) && !unicode.Is(unicode.Co, r) }
	s := string(b)
	clean := true
	for _, r := range s {
		if drop(r) {
			clean = false
			break
		}
	}
	if clean {
		return b
	}
	var out strings.Builder
	csi := false
	for _, r := range s {
		switch {
		case csi:
			csi = !(r >= 0x40 && r <= 0x7e)
		case r == 0x9b:
			csi = true
		case !drop(r):
			out.WriteRune(r)
		}
	}
	return []byte(out.String())
}

func Unsafe(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return unicode.IsControl(r) || textsafe.Hidden(r)
}
