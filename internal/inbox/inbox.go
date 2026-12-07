package inbox

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/MateoV101/shadowsync-cli/internal/textsafe"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

const (
	StateDir  = ".shadowsync"
	ItemsFile = "inbox.jsonl"
	MetaFile  = "inbox.json"
	CursorDir = "inbox.cur"
	ReadFile  = "inbox.read"
	lockFile  = "inbox.lock"
)

const (
	KeepItems  = 500
	KeepRecent = 48 * time.Hour
	KeepUrgent = 7 * 24 * time.Hour
	KeepMax    = 5000
	CursorTTL  = 7 * 24 * time.Hour
)

const (
	Human  = "human"
	Plugin = "plugin"
)

type Item struct {
	ID     int64  `json:"id"`
	TS     string `json:"ts"`
	Op     string `json:"op"`
	Device string `json:"device"`
	Agent  string `json:"agent"`
	Kind   string `json:"kind"`
	Sev    string `json:"sev"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Path   string `json:"path"`
}

func (it Item) Time() time.Time {
	t, _ := time.Parse(time.RFC3339, it.TS)
	return t
}

func FromBroadcast(b client.Broadcast) Item {
	ts := ""
	if !b.CreatedAt.IsZero() {
		ts = b.CreatedAt.UTC().Format(time.RFC3339)
	}
	return Item{ID: b.ID, TS: ts, Op: b.Operator, Device: b.Device, Agent: b.Agent, Kind: b.Kind,
		Sev: b.Severity, Title: b.Title, Body: b.Body, Path: b.Path}
}

type Meta struct {
	V      int   `json:"v"`
	Latest int64 `json:"latest"`

	Fetched string `json:"fetched"`

	Supported bool `json:"supported"`
}

func dir(root string) string     { return filepath.Join(root, StateDir) }
func file(root, n string) string { return filepath.Join(dir(root), n) }

func State(root string) Meta {
	var m Meta
	if b, err := os.ReadFile(file(root, MetaFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func SetState(root string, m Meta) error {
	m.V = 1
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return filelock.WriteFile(filepath.Join(dir(root), MetaFile), b, 0o600)
}

func Latest(root string) int64 {
	n := State(root).Latest
	for _, it := range ReadAfter(root, n) {
		n = max(n, it.ID)
	}
	return n
}

func lock(root string) (unlock func(), err error) {
	if err := os.MkdirAll(dir(root), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		f, ok, err := filelock.TryLock(file(root, lockFile))
		if err != nil {
			return nil, err
		}
		if ok {
			return func() { f.Close() }, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("inbox is locked by another process")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var lockWait = 5 * time.Second

func Append(root string, items []Item) (latest int64, added int, err error) {
	unlock, err := lock(root)
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	raw, _ := os.ReadFile(file(root, ItemsFile))
	latest = State(root).Latest
	for _, it := range parse(raw) {
		latest = max(latest, it.ID)
	}
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b Item) int { return cmp.Compare(a.ID, b.ID) })
	var buf bytes.Buffer
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		buf.WriteByte('\n')
	}
	start := buf.Len()
	for _, it := range sorted {
		if it.ID <= latest {
			continue
		}
		b, err := json.Marshal(sanitize(it))
		if err != nil {
			return latest, added, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
		latest = it.ID
		added++
	}
	if buf.Len() == start {
		return latest, 0, nil
	}
	f, err := os.OpenFile(file(root, ItemsFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, 0, err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		return 0, 0, err
	}
	return latest, added, f.Close()
}

func ReadAfter(root string, id int64) []Item {
	raw, err := os.ReadFile(file(root, ItemsFile))
	if err != nil {
		return nil
	}
	var out []Item
	for _, it := range parse(raw) {
		if it.ID > id {
			out = append(out, it)
		}
	}
	return out
}

func parse(raw []byte) []Item {
	var out []Item
	for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var it Item
		if json.Unmarshal(line, &it) == nil && it.ID > 0 {
			out = append(out, it)
		}
	}
	return out
}

func ConsumerName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 100 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	n := b.String()
	if strings.Trim(n, ".") == "" {
		return ""
	}
	return n
}

func Cursor(root, consumer string) (int64, bool) {
	n := ConsumerName(consumer)
	if n == "" {
		return 0, false
	}
	b, err := os.ReadFile(filepath.Join(dir(root), CursorDir, n))
	if err != nil {
		return 0, false
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || id < 0 {
		return 0, false
	}
	return id, true
}

func SetCursor(root, consumer string, id int64) error {
	n := ConsumerName(consumer)
	if n == "" {
		return fmt.Errorf("invalid inbox consumer %q", consumer)
	}
	return filelock.WriteFile(filepath.Join(dir(root), CursorDir, n), []byte(strconv.FormatInt(id, 10)), 0o600)
}

func Claim(root, consumer string, pick func(cur int64, ok bool, latest int64) []Item) ([]Item, error) {
	unlock, err := lock(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	latest := Latest(root)
	cur, ok := Cursor(root, consumer)
	items := pick(cur, ok, latest)
	next := latest
	for _, it := range items {
		next = max(next, it.ID)
	}
	if !ok || cur != next {
		if err := SetCursor(root, consumer, next); err != nil {
			return nil, err
		}
	}
	return items, nil
}

func ReadMark(root string) int64 {
	b, err := os.ReadFile(file(root, ReadFile))
	if err != nil {
		return 0
	}
	id, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}

func MarkRead(root string, seen func(Item) bool) (int64, error) {
	unlock, err := lock(root)
	if err != nil {
		return 0, err
	}
	defer unlock()
	cur := ReadMark(root)
	if _, err := os.Stat(file(root, ReadFile)); err != nil {
		cur, _ = Cursor(root, Human)
	}
	next := cur
	for _, it := range ReadAfter(root, cur) {
		if !seen(it) {
			break
		}
		next = it.ID
	}
	if next == cur {
		return cur, nil
	}
	return next, filelock.WriteFile(filepath.Join(dir(root), ReadFile), []byte(strconv.FormatInt(next, 10)), 0o600)
}

func Compact(root string) error {
	unlock, err := lock(root)
	if err != nil {
		return err
	}
	defer unlock()
	raw, err := os.ReadFile(file(root, ItemsFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var lines [][]byte
	for line := range bytes.SplitSeq(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	if kept := keepLines(lines, time.Now()); len(kept) < len(lines) {
		out := append(bytes.Join(kept, []byte{'\n'}), '\n')
		if err := filelock.WriteFile(filepath.Join(dir(root), ItemsFile), out, 0o600); err != nil {
			return err
		}
	}
	d := filepath.Join(dir(root), CursorDir)
	ents, _ := os.ReadDir(d)
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		old := time.Since(fi.ModTime())
		switch {
		case strings.HasPrefix(e.Name(), ".tmp-") && old > time.Hour:
		case e.Name() == Human || e.Name() == Plugin || old < CursorTTL:
			continue
		}
		_ = os.Remove(filepath.Join(d, e.Name()))
	}
	return nil
}

func keepLines(lines [][]byte, now time.Time) [][]byte {
	if len(lines) <= KeepItems {
		return lines
	}
	var kept [][]byte
	for i, l := range lines {
		keep := i >= len(lines)-KeepItems
		if !keep {
			var it struct {
				TS  string `json:"ts"`
				Sev string `json:"sev"`
			}
			if json.Unmarshal(l, &it) == nil {
				if t, err := time.Parse(time.RFC3339, it.TS); err == nil {
					age := now.Sub(t)
					keep = age < KeepRecent || age < KeepUrgent && (it.Sev == "high" || it.Sev == "critical")
				}
			}
		}
		if keep {
			kept = append(kept, l)
		}
	}
	if len(kept) > KeepMax {
		kept = kept[len(kept)-KeepMax:]
	}
	return kept
}

func unsafe(r rune) bool {
	return unicode.IsControl(r) || textsafe.Hidden(r)
}

func cleanText(s string, multiline bool, n int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", " ", "\n", " ", "\n", "\t", " ").Replace(s)
	if !multiline {
		s = strings.ReplaceAll(s, "\n", " / ")
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= n {
			break
		}
		if r == '\n' || !unsafe(r) {
			b.WriteRune(r)
			count++
		}
	}
	return strings.TrimSpace(b.String())
}

func cleanName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 64 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitize(it Item) Item {
	out := Item{ID: it.ID, Op: cleanName(it.Op), Device: cleanName(it.Device), Agent: cleanName(it.Agent),
		Kind: cleanName(it.Kind), Sev: cleanName(it.Sev),
		Title: cleanText(it.Title, false, client.MaxBroadcastTitle),
		Body:  cleanText(it.Body, true, client.MaxBroadcastBody)}
	if t := it.Time(); !t.IsZero() {
		out.TS = t.UTC().Format(time.RFC3339)
	}
	if c, err := pathnorm.Clean(it.Path); err == nil && c == it.Path {
		out.Path = c
	}
	return out
}
