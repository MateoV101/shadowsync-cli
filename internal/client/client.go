package client

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Credentials struct {
	Operator string `json:"operator"`
	Device   string `json:"device"`
	CertPEM  string `json:"cert"`
	KeyPEM   string `json:"key"`
	CAPEM    string `json:"ca"`
}

const (
	CodeEnrollInvalid = "enroll_code_invalid"
	CodeEnrollExpired = "enroll_code_expired"
	CodeEnrollUsed    = "enroll_code_used"
	CodeEnrollRevoked = "enroll_code_revoked"
	CodeRateLimited   = "rate_limited"
	CodeNotDeviceCode = "device_code_required"
)

var enrollCodeRe = regexp.MustCompile(`^ssc_[0-9a-f]{16}_[a-z2-7]{32}\.[0-9a-f]{64}$`)

var ErrMalformedCode = errors.New("this isn't a complete device code (ssc_<id>_<secret>.<64-character server fingerprint>): copy it again from the web console")

var ErrPinMismatch = errors.New("the server's certificate doesn't match the fingerprint in the code")

type Client struct {
	base    string
	timeout time.Duration

	mu     sync.Mutex
	http   *http.Client
	creds  Credentials
	onAuth func(ctx context.Context, rejected Credentials) (Credentials, error)
}

const DefaultTimeout = time.Minute

const MinTransferRate = 64 << 10

var ErrTimeout = errors.New("request timed out")

const MaxDownload = 1 << 30

func (c *Client) deadline(ctx context.Context, size int64) (rctx context.Context, extend func(int64), stop func()) {
	if c.timeout <= 0 {
		return ctx, func(int64) {}, func() {}
	}
	rctx, cancel := context.WithCancelCause(ctx)
	allow := func(n int64) time.Duration { return c.timeout + time.Duration(max(n, 0)/MinTransferRate)*time.Second }
	t := time.AfterFunc(allow(size), func() { cancel(ErrTimeout) })
	extend = func(n int64) {
		if n < 0 {
			t.Stop()
			return
		}
		t.Reset(allow(n))
	}
	return rctx, extend, func() { t.Stop(); cancel(context.Canceled) }
}

func timedOut(ctx context.Context, err error, what string) error {
	if err != nil && errors.Is(context.Cause(ctx), ErrTimeout) {
		return fmt.Errorf("%s: %w", what, ErrTimeout)
	}
	return err
}

type APIError struct {
	Status  int
	Message string
	Code    string
}

func (e *APIError) Error() string { return fmt.Sprintf("%d: %s", e.Status, e.Message) }

func CodeOf(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func StatusOf(err error) int {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

func Login(ctx context.Context, publicURL, code string) (Credentials, error) {
	code = strings.TrimSpace(code)
	if !enrollCodeRe.MatchString(code) {
		return Credentials{}, ErrMalformedCode
	}
	_, pin, _ := strings.Cut(code, ".")
	keyPEM, csrPEM, err := NewDeviceKeyAndCSR()
	if err != nil {
		return Credentials{}, err
	}
	hc := pinnedHTTP(pin)
	body, _ := json.Marshal(map[string]string{"key": code, "csr": string(csrPEM)})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(publicURL, "/")+"/v1/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return Credentials{}, err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return Credentials{}, err
	}
	var out struct{ Cert, CA, Operator, Device string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Credentials{}, err
	}
	ca, err := ParseCertPEM([]byte(out.CA))
	if err != nil || !strings.HasPrefix(Fingerprint(ca), pin) {
		return Credentials{}, errors.New("returned CA does not match pinned fingerprint")
	}
	return Credentials{Operator: out.Operator, Device: out.Device, CertPEM: out.Cert, KeyPEM: string(keyPEM), CAPEM: out.CA}, nil
}

func verifyPinned(chain []*x509.Certificate, pin string) error {
	if len(chain) == 0 {
		return errors.New("no server certificate")
	}
	for _, c := range chain[1:] {
		if strings.HasPrefix(Fingerprint(c), pin) {
			pool := x509.NewCertPool()
			pool.AddCert(c)
			_, err := chain[0].Verify(x509.VerifyOptions{Roots: pool})
			return err
		}
	}
	return ErrPinMismatch
}

func New(apiURL string, c Credentials) (*Client, error) {
	hc, err := mtlsClient(c)
	if err != nil {
		return nil, err
	}
	return &Client{base: strings.TrimRight(apiURL, "/"), http: hc, creds: c, timeout: DefaultTimeout}, nil
}

func mtlsClient(c Credentials) (*http.Client, error) {
	cert, err := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(c.CAPEM)) {
		return nil, errors.New("invalid CA PEM")
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
	}}
	return &http.Client{Transport: identify(tr)}, nil
}

func (c *Client) Credentials() Credentials {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.creds
}

func (c *Client) SetCredentials(n Credentials) error {
	hc, err := mtlsClient(n)
	if err != nil {
		return err
	}
	c.mu.Lock()
	old := c.http
	c.http, c.creds = hc, n
	c.mu.Unlock()
	old.CloseIdleConnections()
	return nil
}

func (c *Client) OnAuthFailure(fn func(ctx context.Context, rejected Credentials) (Credentials, error)) {
	c.mu.Lock()
	c.onAuth = fn
	c.mu.Unlock()
}

func (c *Client) httpc() *http.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.http
}

func (c *Client) reauth(ctx context.Context, err error) bool {
	if !IsCertRejected(err) {
		return false
	}
	c.mu.Lock()
	fn, cur := c.onAuth, c.creds
	c.mu.Unlock()
	if fn == nil {
		return false
	}
	n, ferr := fn(ctx, cur)
	if ferr != nil || n.CertPEM == "" || n.CertPEM == cur.CertPEM {
		return false
	}
	return c.SetCredentials(n) == nil
}

func checkStatus(resp *http.Response) error {
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusNotModified {
		return nil
	}
	var e struct{ Error, Code string }
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = json.Unmarshal(b, &e)
	if e.Error == "" {
		e.Error = strings.TrimSpace(string(b))
	}
	return &APIError{Status: resp.StatusCode, Message: e.Error, Code: e.Code}
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, hdr map[string]string, out any) error {
	err := c.doOnce(ctx, method, path, body, hdr, out)
	if s, ok := body.(io.Seeker); (ok || body == nil) && c.reauth(ctx, err) {
		if ok {
			if _, serr := s.Seek(0, io.SeekStart); serr != nil {
				return err
			}
		}
		err = c.doOnce(ctx, method, path, body, hdr, out)
	}
	return err
}

func (c *Client) doOnce(ctx context.Context, method, path string, body io.Reader, hdr map[string]string, out any) error {
	var size int64
	if b, ok := body.(interface{ Len() int }); ok {
		size = int64(b.Len())
	}
	rctx, extend, stop := c.deadline(ctx, size)
	defer stop()
	err := c.send(rctx, extend, method, path, body, hdr, out)
	return timedOut(rctx, err, method+" "+path)
}

func (c *Client) send(ctx context.Context, extend func(int64), method, path string, body io.Reader, hdr map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.httpc().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}
	if out != nil {
		extend(resp.ContentLength)
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *Client) postJSON(ctx context.Context, path string, in, out any) error {
	b, _ := json.Marshal(in)
	return c.do(ctx, http.MethodPost, path, bytes.NewReader(b), map[string]string{"Content-Type": "application/json"}, out)
}

func filePath(eng, p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/v1/eng/" + url.PathEscape(eng) + "/files/" + strings.Join(segs, "/")
}

type PutOptions struct {
	IfMatch     string
	IfNoneMatch bool
}

type PutResult struct {
	ETag  string `json:"etag"`
	Seq   int64  `json:"seq"`
	Owner string `json:"owner"`
	Size  int64  `json:"size"`
}

func (c *Client) Put(ctx context.Context, eng, p string, data []byte, o PutOptions) (PutResult, error) {
	sum := sha256.Sum256(data)
	h := map[string]string{"X-Content-SHA256": hex.EncodeToString(sum[:])}
	if o.IfMatch != "" {
		h["If-Match"] = `"` + o.IfMatch + `"`
	}
	if o.IfNoneMatch {
		h["If-None-Match"] = "*"
	}
	body := data
	if z := gzipIfWorthIt(p, data); z != nil {
		body = z
		h["Content-Encoding"] = "gzip"
	}
	var res PutResult
	err := c.do(ctx, http.MethodPut, filePath(eng, p), bytes.NewReader(body), h, &res)
	return res, err
}

func gzipIfWorthIt(p string, data []byte) []byte {
	if len(data) < 1024 || !compressiblePath(p) {
		return nil
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err := zw.Write(data); err != nil || zw.Close() != nil {
		return nil
	}
	if buf.Len() > len(data)*9/10 {
		return nil
	}
	return buf.Bytes()
}

var incompressibleExt = map[string]bool{
	".gz": true, ".tgz": true, ".zip": true, ".7z": true, ".xz": true, ".bz2": true, ".zst": true, ".rar": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".mp4": true, ".mov": true, ".mp3": true,
	".pdf": true, ".docx": true, ".xlsx": true, ".pptx": true, ".jar": true, ".apk": true, ".ipa": true, ".kdbx": true,
}

func compressiblePath(p string) bool { return !incompressibleExt[strings.ToLower(path.Ext(p))] }

type File struct {
	Data  []byte
	ETag  string
	Owner string
	Seq   int64
}

func (c *Client) Get(ctx context.Context, eng, p string) (File, error) {
	rctx, extend, stop := c.deadline(ctx, 0)
	defer stop()
	f, err := c.get(rctx, extend, eng, p)
	if c.reauth(ctx, err) {
		f, err = c.get(rctx, extend, eng, p)
	}
	return f, timedOut(rctx, err, "GET "+p)
}

func (c *Client) get(ctx context.Context, extend func(int64), eng, p string) (File, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+filePath(eng, p), nil)
	if err != nil {
		return File{}, err
	}
	resp, err := c.httpc().Do(req)
	if err != nil {
		return File{}, err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return File{}, err
	}
	extend(resp.ContentLength)
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownload+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > MaxDownload {
		return File{}, fmt.Errorf("server sent more than %d GiB for one file", MaxDownload>>30)
	}
	seq, _ := strconv.ParseInt(resp.Header.Get("X-Seq"), 10, 64)
	etag := strings.Trim(resp.Header.Get("ETag"), `"`)

	if sum := sha256.Sum256(data); etag != "" && hex.EncodeToString(sum[:]) != etag {
		return File{}, fmt.Errorf("download of %s failed integrity check", p)
	}
	return File{Data: data, ETag: etag, Owner: resp.Header.Get("X-Owner"), Seq: seq}, nil
}

func (c *Client) Delete(ctx context.Context, eng, p, ifMatch string) error {
	h := map[string]string{}
	if ifMatch != "" {
		h["If-Match"] = `"` + ifMatch + `"`
	}
	err := c.do(ctx, http.MethodDelete, filePath(eng, p), nil, h, nil)
	return err
}

type Change struct {
	Seq   int64     `json:"seq"`
	Path  string    `json:"path"`
	Op    string    `json:"op"`
	Owner string    `json:"owner"`
	ETag  string    `json:"etag"`
	Size  int64     `json:"size"`
	Actor string    `json:"actor"`
	TS    time.Time `json:"ts"`
}

type ChangesPage struct {
	Changes []Change `json:"changes"`
	Next    int64    `json:"next"`
	More    bool     `json:"more"`
}

func (c *Client) Changes(ctx context.Context, eng string, since int64, limit int) (ChangesPage, error) {
	var p ChangesPage
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/eng/%s/changes?since=%d&limit=%d", url.PathEscape(eng), since, limit), nil, nil, &p)
	return p, err
}

type FileMeta struct {
	Path    string    `json:"path"`
	Owner   string    `json:"owner"`
	ETag    string    `json:"etag"`
	Size    int64     `json:"size"`
	Seq     int64     `json:"seq"`
	Updated time.Time `json:"updated"`
}

type Snapshot struct {
	Files []FileMeta `json:"files"`
	Seq   int64      `json:"seq"`
}

func (c *Client) Versions(ctx context.Context, eng string, paths []string) (map[string][]string, error) {
	out := map[string][]string{}
	for len(paths) > 0 {
		n := min(len(paths), 1000)
		var resp struct {
			Versions map[string][]string `json:"versions"`
		}
		if err := c.postJSON(ctx, "/v1/eng/"+url.PathEscape(eng)+"/versions", map[string]any{"paths": paths[:n]}, &resp); err != nil {
			return nil, err
		}
		for p, v := range resp.Versions {
			out[p] = v
		}
		paths = paths[n:]
	}
	return out, nil
}

type AccessCheck struct {
	Path string `json:"path"`
	Op   string `json:"op"`
}

type Access struct {
	Allow   bool   `json:"allow"`
	Ignored bool   `json:"ignored,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func (c *Client) Access(ctx context.Context, eng string, checks []AccessCheck) ([]Access, error) {
	var out []Access
	for len(checks) > 0 {
		n := min(len(checks), 1000)
		var resp struct {
			Results []Access `json:"results"`
		}
		if err := c.postJSON(ctx, "/v1/eng/"+url.PathEscape(eng)+"/access", map[string]any{"checks": checks[:n]}, &resp); err != nil {
			return nil, err
		}
		if len(resp.Results) != n {
			return nil, fmt.Errorf("access: %d answers for %d checks", len(resp.Results), n)
		}
		out = append(out, resp.Results...)
		checks = checks[n:]
	}
	return out, nil
}

func (c *Client) Snapshot(ctx context.Context, eng string) (Snapshot, error) {
	var s Snapshot
	err := c.do(ctx, http.MethodGet, "/v1/eng/"+url.PathEscape(eng)+"/snapshot", nil, nil, &s)
	return s, err
}

type Membership struct {
	Engagement string `json:"engagement"`
	Role       string `json:"role"`
}

type Me struct {
	Operator     string         `json:"operator"`
	Device       string         `json:"device"`
	Admin        bool           `json:"admin"`
	CertNotAfter time.Time      `json:"cert_not_after"`
	Memberships  []Membership   `json:"memberships"`
	Versions     *VersionsBrief `json:"versions,omitempty"`
}

func (c *Client) Me(ctx context.Context) (Me, error) {
	var m Me
	err := c.do(ctx, http.MethodGet, "/v1/me", nil, nil, &m)
	return m, err
}

func (c *Client) Members(ctx context.Context, eng string) (map[string]string, error) {
	m := map[string]string{}
	err := c.do(ctx, http.MethodGet, "/v1/eng/"+url.PathEscape(eng)+"/members", nil, nil, &m)
	return m, err
}

func (c *Client) Renew(ctx context.Context) (Credentials, error) {
	csr, err := CSRForKey([]byte(c.Credentials().KeyPEM))
	if err != nil {
		return Credentials{}, err
	}
	var out struct{ Cert, CA string }
	b, _ := json.Marshal(map[string]string{"csr": string(csr)})

	if err := c.doOnce(ctx, http.MethodPost, "/v1/renew", bytes.NewReader(b), map[string]string{"Content-Type": "application/json"}, &out); err != nil {
		return Credentials{}, err
	}
	n := c.Credentials()
	n.CertPEM, n.CAPEM = out.Cert, out.CA
	return n, nil
}

func (c *Client) CreateEngagement(ctx context.Context, id string) error {
	return c.postJSON(ctx, "/v1/admin/engagements", map[string]string{"id": id}, nil)
}

func (c *Client) SetMember(ctx context.Context, eng, operator, role string) error {
	return c.postJSON(ctx, "/v1/admin/members", map[string]string{"engagement": eng, "operator": operator, "role": role}, nil)
}

func (c *Client) Revoke(ctx context.Context, operator, device string) error {
	return c.postJSON(ctx, "/v1/admin/revoke", map[string]string{"operator": operator, "device": device}, nil)
}

func (c *Client) Events(pctx context.Context, eng string, idle time.Duration, onEvent func(name, data string)) error {
	ctx, cancel := context.WithCancel(pctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/eng/"+url.PathEscape(eng)+"/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.httpc().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}

	alive := make(chan struct{}, 1)
	go func() {
		t := time.NewTimer(idle)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-alive:
				if !t.Stop() {
					<-t.C
				}
				t.Reset(idle)
			case <-t.C:
				cancel()
				return
			}
		}
	}()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 64<<10)
	name := ""
	var data []string
	for sc.Scan() {
		select {
		case alive <- struct{}{}:
		default:
		}
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			v := strings.TrimPrefix(line, "data:")
			data = append(data, strings.TrimPrefix(v, " "))
		case line == "":
			if name != "" {
				onEvent(name, strings.Join(data, "\n"))
			}
			name, data = "", nil
		}
	}
	switch {
	case pctx.Err() != nil:
		return pctx.Err()
	case ctx.Err() != nil:
		return errors.New("event stream went silent")
	case sc.Err() != nil:
		return sc.Err()
	}
	return io.EOF
}
