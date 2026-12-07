package client

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

const PluginHeader = "X-SS-Plugin"

var (
	UserAgent     = "ss/dev"
	PluginVersion func() string
)

type identifying struct{ base http.RoundTripper }

func identify(rt http.RoundTripper) http.RoundTripper { return identifying{base: rt} }

func (t identifying) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", UserAgent)
	if PluginVersion != nil {
		if v := PluginVersion(); v != "" {
			r.Header.Set(PluginHeader, v)
		}
	}
	return t.base.RoundTrip(r)
}

type Verdict struct {
	Version         string `json:"version,omitempty"`
	Accepted        bool   `json:"accepted"`
	UpdateAvailable bool   `json:"update_available"`
	Required        bool   `json:"required"`
}

type VersionsBrief struct {
	Server            string     `json:"server"`
	MinSS             string     `json:"min_ss"`
	RecommendedSS     string     `json:"recommended_ss,omitempty"`
	RecommendedPlugin string     `json:"recommended_plugin,omitempty"`
	CheckedAt         *time.Time `json:"checked_at,omitempty"`
	Client            Verdict    `json:"client"`
}

type Download struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Pick struct {
	Version   string    `json:"version"`
	Page      string    `json:"page,omitempty"`
	MinServer string    `json:"min_server,omitempty"`
	MinSS     string    `json:"min_ss,omitempty"`
	Download  *Download `json:"download,omitempty"`
}

type ServerInfo struct {
	Version         string `json:"version"`
	Latest          string `json:"latest,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
}

type Versions struct {
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Server    ServerInfo `json:"server"`
	MinSS     string     `json:"min_ss"`
	SS        *Pick      `json:"ss,omitempty"`
	Plugin    *Pick      `json:"plugin,omitempty"`
	Client    Verdict    `json:"client"`
}

func (c *Client) ReleaseVersions(ctx context.Context, goos, goarch string) (Versions, error) {
	var v Versions
	q := url.Values{"os": {goos}, "arch": {goarch}}
	err := c.do(ctx, http.MethodGet, "/v1/versions?"+q.Encode(), nil, nil, &v)
	return v, err
}
