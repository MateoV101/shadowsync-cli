package e2e

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

type consoleClient struct {
	t      *testing.T
	h      *Harness
	base   string
	hc     *http.Client
	origin string
}

func (h *Harness) consoleClient() *consoleClient {
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: x509Pool(h.CACertPEM)},
	}}
	return &consoleClient{t: h.t, h: h, base: h.ConsoleURL, hc: hc, origin: h.ConsoleURL}
}

func (c *consoleClient) do(method, path string, body any, hdr map[string]string) (int, map[string]any) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+"/console/api/"+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	} else if len(raw) > 0 {
		out["_raw"] = string(raw)
	}
	return resp.StatusCode, out
}

func (c *consoleClient) want(code int, method, path string, body any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body, nil)
	if got != code {
		c.t.Fatalf("%s %s: status %d (%v), want %d", method, path, got, out, code)
	}
	return out
}

func (c *consoleClient) login(user, pw string) (int, map[string]any) {
	return c.do("POST", "login", map[string]string{"username": user, "password": pw}, nil)
}

const newPW = "correct horse battery staple"

func (h *Harness) adminConsole() *consoleClient {
	c := h.consoleClient()
	code, out := c.do("POST", "setup", map[string]string{"code": h.SetupCode, "username": "admin", "password": newPW}, nil)
	switch code {
	case 201:
		return c
	case 409:
		if code, out := c.login("admin", newPW); code != 200 {
			h.t.Fatalf("admin login: %d %v", code, out)
		}
		return c
	}
	h.t.Fatalf("setup: %d %v", code, out)
	return nil
}

func signInFirstTime(t *testing.T, h *Harness, name, tmp string) *consoleClient {
	t.Helper()
	u := h.consoleClient()
	if code, out := u.login(name, tmp); code != 200 {
		t.Fatalf("%s first sign-in: %d %v", name, code, out)
	}
	own := name + "-own-long-password"
	u.want(200, "POST", "password", map[string]string{"current": tmp, "new": own})
	if code, out := u.login(name, own); code != 200 {
		t.Fatalf("%s sign-in: %d %v", name, code, out)
	}
	return u
}
