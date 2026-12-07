package inbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func item(id int64, op string) Item {
	return Item{ID: id, TS: time.Now().UTC().Format(time.RFC3339), Op: op, Device: "dev1", Agent: "claude",
		Kind: "finding", Sev: "high", Title: fmt.Sprintf("title %d", id), Body: "body"}
}

func ids(items []Item) string {
	var s []string
	for _, it := range items {
		s = append(s, fmt.Sprint(it.ID))
	}
	return strings.Join(s, ",")
}

func TestAppendDedupesAndIgnoresOld(t *testing.T) {
	root := t.TempDir()
	latest, n, err := Append(root, []Item{item(3, "a"), item(1, "a"), item(2, "a"), item(2, "a")})
	if err != nil || latest != 3 || n != 3 {
		t.Fatalf("append: latest %d, added %d, %v", latest, n, err)
	}

	if latest, n, _ = Append(root, []Item{item(2, "a"), item(3, "a"), item(4, "a")}); latest != 4 || n != 1 {
		t.Fatalf("second append: latest %d, added %d", latest, n)
	}
	if got := ids(ReadAfter(root, 0)); got != "1,2,3,4" {
		t.Fatalf("all: %s", got)
	}
	if got := ids(ReadAfter(root, 2)); got != "3,4" {
		t.Fatalf("after 2: %s", got)
	}

	if err := SetState(root, Meta{Latest: 10, Supported: true}); err != nil {
		t.Fatal(err)
	}
	if _, n, _ = Append(root, []Item{item(9, "a")}); n != 0 {
		t.Fatal("appended an id below inbox.json's latest")
	}
	if m := State(root); m.V != 1 || m.Latest != 10 || !m.Supported {
		t.Fatalf("state %+v", m)
	}
	if Latest(root) != 10 {
		t.Fatalf("Latest %d", Latest(root))
	}

	f, _ := os.OpenFile(filepath.Join(root, StateDir, ItemsFile), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"id":11,"tit`)
	f.Close()
	if _, n, _ = Append(root, []Item{item(12, "a")}); n != 1 {
		t.Fatal("append after a torn line")
	}
	if got := ids(ReadAfter(root, 0)); got != "1,2,3,4,12" {
		t.Fatalf("after torn line: %s", got)
	}
}

func TestConcurrentAppendAndRead(t *testing.T) {
	root := t.TempDir()
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := range 25 {

				id := int64(i*4 + 1)
				if _, _, err := Append(root, []Item{item(id, "a"), item(id+1, "a"), item(id+2, "a"), item(id+3, "a")}); err != nil {
					t.Errorf("writer %d: %v", w, err)
				}
			}
		})
	}
	stop := make(chan struct{})
	var rg sync.WaitGroup
	rg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			prev := int64(0)
			for _, it := range ReadAfter(root, 0) {
				if it.ID <= prev {
					t.Errorf("out of order: %d after %d", it.ID, prev)
				}
				prev = it.ID
			}
		}
	})
	wg.Wait()
	close(stop)
	rg.Wait()
	got := ReadAfter(root, 0)
	if len(got) != 100 || got[0].ID != 1 || got[99].ID != 100 {
		t.Fatalf("%d items: %s", len(got), ids(got))
	}
}

func TestCursorsPerConsumer(t *testing.T) {
	root := t.TempDir()
	if _, ok := Cursor(root, "claude-s1"); ok {
		t.Fatal("cursor before any was set")
	}
	if err := SetCursor(root, "claude-s1", 5); err != nil {
		t.Fatal(err)
	}
	if err := SetCursor(root, "codex-s1", 9); err != nil {
		t.Fatal(err)
	}
	if c, ok := Cursor(root, "claude-s1"); !ok || c != 5 {
		t.Fatalf("claude cursor %d %v", c, ok)
	}
	if c, _ := Cursor(root, "codex-s1"); c != 9 {
		t.Fatalf("codex cursor %d", c)
	}

	for _, bad := range []string{"", ".", "..", "..."} {
		if SetCursor(root, bad, 1) == nil {
			t.Errorf("cursor %q accepted", bad)
		}
	}
	if err := SetCursor(root, "claude-../../x", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, StateDir, CursorDir, "claude-.._.._x")); err != nil {
		t.Fatalf("sanitized cursor file: %v", err)
	}
	if n := ConsumerName(strings.Repeat("x", 300)); len(n) != 100 {
		t.Fatalf("long name: %d", len(n))
	}
	if n := ConsumerName("claude-ab/c d\u202e"); n != "claude-ab_c_d_" {
		t.Fatalf("name %q", n)
	}
}

func TestCompact(t *testing.T) {
	root := t.TempDir()
	var items []Item
	week := time.Now().Add(-8 * 24 * time.Hour).UTC().Format(time.RFC3339)
	for i := range 620 {
		it := item(int64(i+1), "a")
		it.TS = week
		items = append(items, it)
	}
	if _, _, err := Append(root, items); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"claude-old", "claude-new", Human, Plugin} {
		if err := SetCursor(root, c, 1); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, c := range []string{"claude-old", Human, Plugin} {
		if err := os.Chtimes(filepath.Join(root, StateDir, CursorDir, c), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := Compact(root); err != nil {
		t.Fatal(err)
	}
	got := ReadAfter(root, 0)
	if len(got) != KeepItems || got[0].ID != 121 || got[len(got)-1].ID != 620 {
		t.Fatalf("after compact: %d items, first %d", len(got), got[0].ID)
	}
	if _, ok := Cursor(root, "claude-old"); ok {
		t.Fatal("stale cursor kept")
	}
	for _, c := range []string{"claude-new", Human, Plugin} {
		if _, ok := Cursor(root, c); !ok {
			t.Fatalf("cursor %s removed", c)
		}
	}

	if _, n, _ := Append(root, []Item{item(5, "a")}); n != 0 {
		t.Fatal("old id appended after compaction")
	}
}

func TestSanitizeOnWrite(t *testing.T) {
	root := t.TempDir()
	in := Item{ID: 1, TS: "2026-11-25T14:02:00+01:00", Op: "ali\x1bce", Device: "d\u202e1", Agent: "claude", Kind: "finding", Sev: "high",
		Title: "SQLi\n\x1b[31mred\u202e" + strings.Repeat("x", 200), Body: "line1\r\nline2\x00\u2066", Path: "../etc/passwd"}
	if _, _, err := Append(root, []Item{in}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, StateDir, ItemsFile))
	var got Item
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Op != "alice" || got.Device != "d1" || got.Path != "" || got.TS != "2026-11-25T13:02:00Z" {
		t.Fatalf("names/path/ts: %+v", got)
	}
	if strings.ContainsAny(got.Title, "\n\x1b\u202e") || !strings.HasPrefix(got.Title, "SQLi / [31mred") || utf8.RuneCountInString(got.Title) > 120 {
		t.Fatalf("title %q", got.Title)
	}
	if got.Body != "line1\nline2" {
		t.Fatalf("body %q", got.Body)
	}
	if !strings.HasSuffix(string(raw), "\n") || strings.Count(string(raw), "\n") != 1 {
		t.Fatalf("not one line: %q", raw)
	}
}

func TestCompactKeepsRecentAndUrgent(t *testing.T) {
	root := t.TempDir()
	at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	var items []Item
	add := func(op, sev string, age time.Duration) {
		it := item(int64(len(items)+1), op)
		it.Sev, it.TS = sev, at(age)
		items = append(items, it)
	}
	add("carol", "info", 10*24*time.Hour)
	add("carol", "critical", 5*24*time.Hour)
	add("carol", "info", 3*24*time.Hour)
	add("bob", "critical", 30*time.Hour)
	add("bob", "info", 40*time.Hour)
	for range KeepItems {
		add("mallory", "info", time.Minute)
	}
	if _, _, err := Append(root, items); err != nil {
		t.Fatal(err)
	}
	if err := Compact(root); err != nil {
		t.Fatal(err)
	}
	got := ReadAfter(root, 0)
	if len(got) != KeepItems+3 || got[0].ID != 2 || got[1].ID != 4 || got[2].ID != 5 {
		t.Fatalf("kept %d, first %s", len(got), ids(got[:3]))
	}
}

func TestMarkReadOnlyPastWhatWasShown(t *testing.T) {
	root := t.TempDir()
	var items []Item
	for i := int64(1); i <= 7; i++ {
		items = append(items, item(i, "bob"))
	}
	if _, _, err := Append(root, items); err != nil {
		t.Fatal(err)
	}
	_, seen := RenderSeen(items, Self{Operator: "alice"}, MaxRenderItems)
	if len(seen) != MaxRenderItems || seen[1] || seen[2] {
		t.Fatalf("render showed %v, want the newest %d", seen, MaxRenderItems)
	}
	if n, err := MarkRead(root, func(it Item) bool { return seen[it.ID] }); err != nil || n != 0 || ReadMark(root) != 0 {
		t.Fatalf("read mark moved past broadcasts nobody saw: %d %v", n, err)
	}
	seen[1], seen[2] = true, true
	if n, _ := MarkRead(root, func(it Item) bool { return seen[it.ID] }); n != 7 || ReadMark(root) != 7 {
		t.Fatalf("read mark %d, want 7", ReadMark(root))
	}
	if n, _ := MarkRead(root, func(it Item) bool { return it.ID <= 3 }); n != 7 || ReadMark(root) != 7 {
		t.Fatalf("read mark went backwards to %d", ReadMark(root))
	}
	own := item(8, "alice")
	own.Device, own.Agent = "devA", "codex"
	if _, _, err := Append(root, []Item{own, item(9, "bob")}); err != nil {
		t.Fatal(err)
	}
	_, seen = RenderSeen(ReadAfter(root, 7), Self{Operator: "alice", Device: "devA", Agent: "codex"}, MaxRenderItems)
	if n, _ := MarkRead(root, func(it Item) bool { return seen[it.ID] }); n != 9 {
		t.Fatalf("an agent's own broadcast should count as seen: read mark %d", n)
	}
}

func TestMarkReadStartsFromWhatThePersonRead(t *testing.T) {
	root := t.TempDir()
	var items []Item
	for i := int64(1); i <= 4; i++ {
		items = append(items, item(i, "bob"))
	}
	if _, _, err := Append(root, items); err != nil {
		t.Fatal(err)
	}
	if err := SetCursor(root, Human, 2); err != nil {
		t.Fatal(err)
	}
	if n, err := MarkRead(root, func(it Item) bool { return it.ID >= 3 }); err != nil || n != 4 {
		t.Fatalf("read mark %d %v, want 4", n, err)
	}
}
