package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

var (
	BroadcastKinds      = []string{"finding", "data", "note"}
	BroadcastSeverities = []string{"info", "low", "medium", "high", "critical"}
	BroadcastAgents     = []string{"claude", "codex"}
)

const (
	MaxBroadcastTitle = 120
	MaxBroadcastBody  = 1000

	MaxBroadcastPage = 200
)

type BroadcastIn struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Path     string `json:"path"`
	Agent    string `json:"agent"`
}

func (b BroadcastIn) Validate() error {
	switch {
	case !slices.Contains(BroadcastKinds, b.Kind):
		return fmt.Errorf("kind must be one of %s", strings.Join(BroadcastKinds, ", "))
	case !slices.Contains(BroadcastSeverities, b.Severity):
		return fmt.Errorf("severity must be one of %s", strings.Join(BroadcastSeverities, ", "))
	case b.Agent != "" && !slices.Contains(BroadcastAgents, b.Agent):
		return fmt.Errorf("agent must be %s (or none)", strings.Join(BroadcastAgents, " or "))
	case !utf8.ValidString(b.Title) || !utf8.ValidString(b.Body):
		return errors.New("title and body must be valid UTF-8")
	case strings.TrimSpace(b.Title) == "":
		return errors.New("a broadcast needs a title")
	case strings.ContainsRune(b.Title, '\r') || strings.ContainsRune(b.Body, '\r'):
		return errors.New("title and body must use plain newlines (no carriage returns)")
	case strings.Trim(b.Title, "\n") != b.Title:
		return errors.New("the title can't start or end with a newline")
	case utf8.RuneCountInString(b.Title) > MaxBroadcastTitle:
		return fmt.Errorf("the title is longer than %d characters", MaxBroadcastTitle)
	case utf8.RuneCountInString(b.Body) > MaxBroadcastBody:
		return fmt.Errorf("the body is longer than %d characters (put the details in a note and give its --note)", MaxBroadcastBody)
	}
	if b.Path != "" {
		if c, err := pathnorm.Clean(b.Path); err != nil || c != b.Path || pathnorm.Ignored(c) {
			return fmt.Errorf("path %q isn't a clean path to a synced note in the vault (like facts/findings/x.md)", b.Path)
		}
	}
	return nil
}

type Broadcast struct {
	ID        int64     `json:"id"`
	Operator  string    `json:"operator"`
	Device    string    `json:"device"`
	Agent     string    `json:"agent"`
	Kind      string    `json:"kind"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Path      string    `json:"path"`
	CreatedAt time.Time `json:"created_at"`
}

type BroadcastPage struct {
	Broadcasts []Broadcast `json:"broadcasts"`
	Latest     int64       `json:"latest"`
}

func (c *Client) PostBroadcast(ctx context.Context, eng string, in BroadcastIn) (Broadcast, error) {
	var out Broadcast
	err := c.postJSON(ctx, "/v1/eng/"+url.PathEscape(eng)+"/broadcasts", in, &out)
	return out, err
}

func (c *Client) ListBroadcasts(ctx context.Context, eng string, after int64, limit int) (BroadcastPage, error) {
	var p BroadcastPage
	q := url.Values{"after": {fmt.Sprint(after)}, "limit": {fmt.Sprint(limit)}}
	err := c.do(ctx, http.MethodGet, "/v1/eng/"+url.PathEscape(eng)+"/broadcasts?"+q.Encode(), nil, nil, &p)
	return p, err
}
