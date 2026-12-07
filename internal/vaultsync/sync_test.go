package vaultsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

type fobj struct {
	data  []byte
	etag  string
	owner string
}

type fake struct {
	mu      sync.Mutex
	files   map[string]fobj
	log     []client.Change
	seq     int64
	deny    map[string]bool
	maxSize int
	puts    int
}

func newFake() *fake { return &fake{files: map[string]fobj{}, deny: map[string]bool{}} }

func (f *fake) Put(_ context.Context, _, p string, data []byte, o client.PutOptions) (client.PutResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.puts++
	if f.maxSize > 0 && len(data) > f.maxSize {
		return client.PutResult{}, &client.APIError{Status: 413, Message: "too big"}
	}
	cur, ok := f.files[p]
	if o.IfNoneMatch && ok {
		return client.PutResult{}, &client.APIError{Status: 412, Message: "exists"}
	}
	if o.IfMatch != "" && (!ok || cur.etag != o.IfMatch) {
		return client.PutResult{}, &client.APIError{Status: 412, Message: "mismatch"}
	}
	return f.put(p, data, "op"), nil
}

func (f *fake) put(p string, data []byte, owner string) client.PutResult {
	s := sha256.Sum256(data)
	e := hex.EncodeToString(s[:])
	f.seq++
	f.files[p] = fobj{data: append([]byte(nil), data...), etag: e, owner: owner}
	f.log = append(f.log, client.Change{Seq: f.seq, Path: p, Op: "put", ETag: e, Owner: owner})
	return client.PutResult{ETag: e, Seq: f.seq, Owner: owner}
}

func (f *fake) Get(_ context.Context, _, p string) (client.File, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.files[p]
	if !ok {
		return client.File{}, &client.APIError{Status: 404}
	}
	return client.File{Data: append([]byte(nil), o.data...), ETag: o.etag, Owner: o.owner}, nil
}

func (f *fake) Delete(_ context.Context, _, p, ifMatch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.files[p]
	if !ok {
		return &client.APIError{Status: 404}
	}
	if ifMatch != "" && o.etag != ifMatch {
		return &client.APIError{Status: 412}
	}
	f.del(p)
	return nil
}

func (f *fake) del(p string) {
	delete(f.files, p)
	f.seq++
	f.log = append(f.log, client.Change{Seq: f.seq, Path: p, Op: "delete"})
}

func (f *fake) Changes(_ context.Context, _ string, since int64, _ int) (client.ChangesPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []client.Change
	for _, c := range f.log {
		if c.Seq > since {
			out = append(out, c)
		}
	}
	return client.ChangesPage{Changes: out, Next: f.seq}, nil
}

func (f *fake) Snapshot(context.Context, string) (client.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var s client.Snapshot
	for p, o := range f.files {
		s.Files = append(s.Files, client.FileMeta{Path: p, ETag: o.etag, Owner: o.owner})
	}
	sort.Slice(s.Files, func(i, j int) bool { return s.Files[i].Path < s.Files[j].Path })
	s.Seq = f.seq
	return s, nil
}

func (f *fake) Versions(context.Context, string, []string) (map[string][]string, error) {
	return nil, &client.APIError{Status: 404}
}

func (f *fake) Access(_ context.Context, _ string, checks []client.AccessCheck) ([]client.Access, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]client.Access, len(checks))
	for i, c := range checks {
		out[i] = client.Access{Allow: !f.deny[c.Op+":"+c.Path]}
	}
	return out, nil
}

func (f *fake) Me(context.Context) (client.Me, error) {
	return client.Me{Operator: "op", Memberships: []client.Membership{{Engagement: "eng", Role: "operator"}}}, nil
}

func openSyncer(tb testing.TB, root string, r Remote) (*Syncer, *[]string) {
	tb.Helper()
	s, err := Open(root, "eng", "op", r, "devabcdefgh")
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	var logs []string
	var mu sync.Mutex
	s.Log = func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, fmt.Sprintf(format, a...))
	}
	return s, &logs
}

func cycle(tb testing.TB, s *Syncer) Report {
	tb.Helper()
	rep, err := s.Cycle(context.Background())
	if err != nil {
		tb.Fatal(err)
	}
	return rep
}

func write(tb testing.TB, root, key, data string) {
	tb.Helper()
	p := filepath.Join(root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		tb.Fatal(err)
	}
}

func read(tb testing.TB, root, key string) string {
	tb.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(key)))
	if err != nil {
		tb.Fatal(err)
	}
	return string(b)
}

func holding(root, data string) []string {
	var out []string
	_ = filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); string(b) == data {
				out = append(out, p)
			}
		}
		return nil
	})
	return out
}

func conflictAfterEdit(t *testing.T, name string) (*Syncer, *fake, string) {
	t.Helper()
	root := t.TempDir()
	f := newFake()
	s, _ := openSyncer(t, root, f)
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return at }
	write(t, root, name, "base")
	cycle(t, s)
	if _, ok := f.files[name]; !ok {
		t.Fatal("not uploaded")
	}
	f.mu.Lock()
	f.put(name, []byte("SERVER EDIT"), "other")
	f.mu.Unlock()
	write(t, root, name, "MY LOCAL EDIT")
	return s, f, root
}

func TestConflictCopyFailureKeepsLocal(t *testing.T) {
	t.Run("long name", func(t *testing.T) {
		name := strings.Repeat("a", 230) + ".bin"
		s, _, root := conflictAfterEdit(t, name)
		rep := cycle(t, s)
		if got := holding(root, "MY LOCAL EDIT"); len(got) != 1 || rep.Conflicts != 1 {
			t.Fatalf("local edit kept at %v, report %s", got, rep)
		}
		if got := read(t, root, name); got != "SERVER EDIT" {
			t.Fatalf("local file holds %q", got)
		}
	})
	t.Run("copy blocked", func(t *testing.T) {
		name := "notes/scan.bin"
		s, _, root := conflictAfterEdit(t, name)
		cn := filepath.Join(root, filepath.FromSlash(s.conflictName(name)))
		if err := os.MkdirAll(cn, 0o755); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			cycle(t, s)
			if got := read(t, root, name); got != "MY LOCAL EDIT" {
				t.Fatalf("local edit replaced by %q while its conflict copy could not be saved", got)
			}
		}
		if err := os.Remove(cn); err != nil {
			t.Fatal(err)
		}
		rep := cycle(t, s)
		if read(t, root, name) != "SERVER EDIT" || read(t, root, s.conflictName(name)) != "MY LOCAL EDIT" || rep.Conflicts != 1 {
			t.Fatalf("after the path is free: report %s", rep)
		}
	})
}

func TestConflictNameFits(t *testing.T) {
	s := &Syncer{Device: "devabcdefgh", Now: time.Now}
	for _, key := range []string{
		"d/" + strings.Repeat("é", 120) + ".md",
		"d/" + strings.Repeat("x", 200) + "." + strings.Repeat("y", 240),
		"d/short.md",
	} {
		cn := s.conflictName(key)
		base := path.Base(cn)
		if len(base) > pathnorm.MaxSegmentLen || !utf8.ValidString(cn) || !strings.Contains(base, ".conflict-devabcde-") {
			t.Fatalf("%q: conflict name %q (%d bytes)", key, cn, len(base))
		}
		if c, err := pathnorm.Clean(cn); err != nil || c != cn {
			t.Fatalf("%q: %v", cn, err)
		}
	}
	if cn := s.conflictName("d/short.md"); !strings.HasPrefix(cn, "d/short.conflict-") || !strings.HasSuffix(cn, ".md") {
		t.Fatalf("short name changed: %q", cn)
	}
}

func TestRemoteDeleteQuarantinesReadOnlyEdit(t *testing.T) {
	root := t.TempDir()
	f := newFake()
	f.put("ro.md", []byte("server"), "other")
	s, _ := openSyncer(t, root, f)
	cycle(t, s)
	f.mu.Lock()
	f.deny["write:ro.md"], f.deny["delete:ro.md"] = true, true
	f.del("ro.md")
	f.mu.Unlock()
	write(t, root, "ro.md", "local edit to a read-only file")
	rep := cycle(t, s)
	got := holding(root, "local edit to a read-only file")
	if len(got) != 1 || !strings.Contains(filepath.ToSlash(got[0]), "/.shadowsync/rejected/") || rep.Reverted != 1 {
		t.Fatalf("edit kept at %v, report %s", got, rep)
	}
	if _, err := os.Stat(filepath.Join(root, "ro.md")); !os.IsNotExist(err) {
		t.Fatalf("ro.md still there: %v", err)
	}
}

func TestSkippedFileNotRehashed(t *testing.T) {
	root := t.TempDir()
	f := newFake()
	f.maxSize = 10
	s, _ := openSyncer(t, root, f)
	write(t, root, "big.pcap", "0123456789abcdef")
	if rep := cycle(t, s); rep.Skipped != 1 {
		t.Fatalf("report %s", rep)
	}
	p := filepath.Join(root, "big.pcap")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	puts := f.puts
	write(t, root, "big.pcap", "ABCDEF0123456789")
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	cycle(t, s)
	if f.puts != puts {
		t.Fatalf("an unchanged skipped file was read again (%d puts)", f.puts-puts)
	}
	write(t, root, "big.pcap", "edited and longer than before")
	if rep := cycle(t, s); f.puts != puts+1 || rep.Skipped != 1 {
		t.Fatalf("an edited skipped file was not retried: %d puts, report %s", f.puts-puts, rep)
	}
}

func TestIdleCycleKeepsState(t *testing.T) {
	root := t.TempDir()
	f := newFake()
	s, _ := openSyncer(t, root, f)
	write(t, root, "a.md", "one")
	cycle(t, s)
	write(t, root, "b.md", "two")
	cycle(t, s)
	cycle(t, s)
	st := filepath.Join(root, StateDir, "state.json")
	before, err := os.Stat(st)
	if err != nil {
		t.Fatal(err)
	}
	prev, _ := os.ReadFile(st)
	time.Sleep(20 * time.Millisecond)
	if rep := cycle(t, s); rep.Changed() {
		t.Fatalf("idle cycle changed: %s", rep)
	}
	if after, _ := os.Stat(st); !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("idle cycle rewrote state.json")
	}
	write(t, root, "c.md", "three")
	cycle(t, s)
	if bak, _ := os.ReadFile(st + ".bak"); string(bak) != string(prev) {
		t.Fatal("state.json.bak does not hold the previous state")
	}
}

func TestSkipLogsOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses the invalid name itself")
	}
	root := t.TempDir()
	s, logs := openSyncer(t, root, newFake())
	write(t, root, "what?.pdf", "x")
	write(t, root, "ok.md", "x")
	links := 0
	if os.Symlink(filepath.Join(root, "ok.md"), filepath.Join(root, "link.md")) == nil {
		links = 1
	}
	for range 3 {
		cycle(t, s)
	}
	n := 0
	for _, l := range *logs {
		if strings.HasPrefix(l, "skipping") {
			n++
		}
	}
	if n != 1+links {
		t.Fatalf("%d skip lines over 3 cycles: %q", n, *logs)
	}
	if err := os.Remove(filepath.Join(root, "what?.pdf")); err != nil {
		t.Fatal(err)
	}
	cycle(t, s)
	write(t, root, "what?.pdf", "x")
	cycle(t, s)
	if m := len(*logs); !strings.HasPrefix((*logs)[m-1], "skipping what?.pdf") {
		t.Fatalf("a skip that comes back is not logged again: %q", *logs)
	}
}

func BenchmarkIdleCycle(b *testing.B) {
	root := b.TempDir()
	for i := range 10000 {
		write(b, root, fmt.Sprintf("d%03d/note-%05d.md", i%200, i), fmt.Sprintf("# note %d\n\nsome text here\n", i))
	}
	s, _ := openSyncer(b, root, newFake())
	cycle(b, s)
	for b.Loop() {
		if rep := cycle(b, s); rep.Changed() {
			b.Fatalf("idle cycle changed: %s", rep)
		}
	}
}
