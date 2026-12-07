package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBroadcastValidate(t *testing.T) {
	ok := BroadcastIn{Kind: "finding", Severity: "high", Title: "SQLi", Body: "details", Path: "facts/findings/x.md", Agent: "claude"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*BroadcastIn){
		"kind":       func(b *BroadcastIn) { b.Kind = "alert" },
		"severity":   func(b *BroadcastIn) { b.Severity = "urgent" },
		"agent":      func(b *BroadcastIn) { b.Agent = "gemini" },
		"no title":   func(b *BroadcastIn) { b.Title = "  " },
		"long title": func(b *BroadcastIn) { b.Title = strings.Repeat("é", 121) },
		"long body":  func(b *BroadcastIn) { b.Body = strings.Repeat("x", 1001) },
		"abs path":   func(b *BroadcastIn) { b.Path = "/etc/passwd" },
		"traversal":  func(b *BroadcastIn) { b.Path = "facts/../x.md" },
		"bad utf8":   func(b *BroadcastIn) { b.Title = "\xff" },
		"cr":         func(b *BroadcastIn) { b.Body = "a\r\nb" },
		"nl title":   func(b *BroadcastIn) { b.Title = "x\n" },
		"ignored":    func(b *BroadcastIn) { b.Path = ".shadowsync/inbox.json" },
	} {
		b := ok
		f(&b)
		if b.Validate() == nil {
			t.Errorf("%s: accepted %+v", name, b)
		}
	}
	edge := ok
	edge.Title, edge.Body, edge.Path, edge.Agent = strings.Repeat("é", 120), strings.Repeat("x", 1000), "", ""
	if err := edge.Validate(); err != nil {
		t.Fatalf("at the limits: %v", err)
	}
}

func TestBroadcastRequests(t *testing.T) {
	var got BroadcastIn
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/eng/acme/broadcasts":
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":41,"operator":"alice","title":"SQLi","created_at":"2026-11-25T14:02:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/eng/acme/broadcasts":
			query = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"broadcasts":[{"id":41,"operator":"alice","kind":"finding","created_at":"2026-11-25T14:02:00Z"}],"latest":41}`))
		case r.URL.Path == "/v1/eng/old/broadcasts":
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := testClient(srv, 5*time.Second)
	ctx := context.Background()
	b, err := c.PostBroadcast(ctx, "acme", BroadcastIn{Kind: "finding", Severity: "high", Title: "SQLi"})
	if err != nil || b.ID != 41 || got.Title != "SQLi" || got.Severity != "high" || !b.CreatedAt.Equal(time.Date(2026, 11, 25, 14, 2, 0, 0, time.UTC)) {
		t.Fatalf("post: %+v %v (sent %+v)", b, err, got)
	}
	p, err := c.ListBroadcasts(ctx, "acme", -1, 20)
	if err != nil || len(p.Broadcasts) != 1 || p.Latest != 41 || p.Broadcasts[0].Kind != "finding" {
		t.Fatalf("list: %+v %v", p, err)
	}
	if query != "after=-1&limit=20" {
		t.Fatalf("query %q", query)
	}
	if _, err := c.ListBroadcasts(ctx, "old", 0, 20); StatusOf(err) != http.StatusNotFound {
		t.Fatalf("old server: %v", err)
	}
}

func TestEventsCarryData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: hello\n\nevent: broadcast\ndata: 41\n\n: ping\n\nevent: seq\ndata:7\ndata: 8\n\n"))
	}))
	defer srv.Close()
	c := testClient(srv, time.Second)
	var got []string
	_ = c.Events(context.Background(), "acme", 5*time.Second, func(n, d string) { got = append(got, n+"="+d) })
	if strings.Join(got, ",") != "hello=,broadcast=41,seq=7\n8" {
		t.Fatalf("events %q", got)
	}
}
