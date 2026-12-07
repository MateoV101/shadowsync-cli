package client

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testClient(srv *httptest.Server, timeout time.Duration) *Client {
	return &Client{base: srv.URL, http: srv.Client(), timeout: timeout}
}

func TestRequestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/me" {
			<-release
		}
		_, _ = w.Write([]byte(`{"operator":"alice"}`))
	}))
	defer srv.Close()
	defer close(release)
	c := testClient(srv, 100*time.Millisecond)
	start := time.Now()
	_, err := c.Me(context.Background())
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 5*time.Second {
		t.Fatalf("Me: %v after %s", err, time.Since(start))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Me(ctx); err == nil || errors.Is(err, ErrTimeout) {
		t.Fatalf("cancelled: %v", err)
	}

	if _, err := c.Members(context.Background(), "acme"); err != nil {
		t.Fatal(err)
	}
}

func TestTimeoutAllowsForSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"etag":"x"}`))
	}))
	defer srv.Close()
	c := testClient(srv, 200*time.Millisecond)

	big := make([]byte, 128<<10)
	_, _ = rand.Read(big)
	if _, err := c.Put(context.Background(), "acme", "x.bin", big, PutOptions{}); err != nil {
		t.Fatalf("large upload timed out: %v", err)
	}
	if _, err := c.Put(context.Background(), "acme", "x.bin", []byte("x"), PutOptions{}); !errors.Is(err, ErrTimeout) {
		t.Fatalf("small slow upload: %v", err)
	}
}

func TestEventsHasNoRequestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: hello\n\n"))
		w.(http.Flusher).Flush()
		time.Sleep(400 * time.Millisecond)
		_, _ = w.Write([]byte("event: seq\n\n"))
	}))
	defer srv.Close()
	c := testClient(srv, 100*time.Millisecond)
	var got []string
	err := c.Events(context.Background(), "acme", 5*time.Second, func(n, _ string) { got = append(got, n) })
	if len(got) != 2 {
		t.Fatalf("events %v, err %v", got, err)
	}
}

func TestTimeoutExtendsForLargeAnswer(t *testing.T) {
	body := []byte(`{"files":[` + strings.Repeat(`{"path":"facts/x.md"},`, 10000) + `{"path":"y"}],"seq":1}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body[:10])
		w.(http.Flusher).Flush()
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write(body[10:])
	}))
	defer srv.Close()
	c := testClient(srv, 150*time.Millisecond)
	s, err := c.Snapshot(context.Background(), "acme")
	if err != nil || len(s.Files) != 10001 {
		t.Fatalf("snapshot: %d files, %v", len(s.Files), err)
	}
}
