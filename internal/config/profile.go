package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
)

type Profile struct {
	Version   int    `json:"version,omitempty"`
	PublicURL string `json:"public_url"`
	APIURL    string `json:"api_url"`
	Operator  string `json:"operator"`
	Device    string `json:"device"`

	Relink string `json:"relink,omitempty"`
}

const ProfileVersion = 1

var ErrNotLoggedIn = errors.New("not logged in")

func LoadProfile() (Profile, client.Credentials, error) {
	var p Profile
	var c client.Credentials
	path := filepath.Join(Home(), "profile.json")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, c, &Error{msg: "this machine isn't logged in.", err: ErrNotLoggedIn, hints: []string{
			"Log in:  ss login <server> <device code>",
			"Get a device code in the web console under Account → Devices → Add device.",
		}}
	}
	if err != nil {
		return p, c, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, c, &Error{msg: fmt.Sprintf("%s is damaged: %v", path, err), err: err,
			hints: []string{"Log in again:  ss login <server> <device code>"}}
	}
	if p.Version > ProfileVersion {
		return p, c, fmt.Errorf("%s was written by a newer ss (format %d): upgrade ss", path, p.Version)
	}

	read := func(n string) (string, error) {
		b, err := os.ReadFile(filepath.Join(Home(), n))
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return string(b), err
	}
	c = client.Credentials{Operator: p.Operator, Device: p.Device}
	for _, f := range []struct {
		name string
		dst  *string
	}{{"cert.pem", &c.CertPEM}, {"key.pem", &c.KeyPEM}, {"ca.pem", &c.CAPEM}} {
		if *f.dst, err = read(f.name); err != nil {
			return p, c, err
		}
	}
	return p, c, nil
}

func SaveProfile(p Profile, c client.Credentials) error {
	p.Version = ProfileVersion
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{"cert.pem", []byte(c.CertPEM)}, {"key.pem", []byte(c.KeyPEM)}, {"ca.pem", []byte(c.CAPEM)}, {"profile.json", b}} {
		if err := filelock.WriteFile(filepath.Join(Home(), f.name), f.data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func AgentMCPConfig(engagement string) string {
	return filepath.Join(Home(), "agent", engagement+"-claude-mcp.json")
}

var owned = []string{"profile.json", "cert.pem", "key.pem", "ca.pem", "config.json", "renew.lock"}

func Logout() error {
	h := Home()
	var files []string
	for _, n := range owned {
		files = append(files, filepath.Join(h, n), filepath.Join(h, "."+n+".tmp"))
	}
	files = append(files, filepath.Join(h, "config.json.tmp"))
	mcp, _ := filepath.Glob(filepath.Join(h, "agent", "*-claude-mcp.json"))
	for _, f := range append(files, mcp...) {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, d := range []string{filepath.Join(h, "agent"), h} {
		if ents, err := os.ReadDir(d); err == nil && len(ents) == 0 {
			_ = os.Remove(d)
		}
	}
	return nil
}

func LockRenewal(ctx context.Context) (unlock func(), err error) {
	if err := os.MkdirAll(Home(), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		f, ok, err := filelock.TryLock(filepath.Join(Home(), "renew.lock"))
		if err != nil {
			return nil, err
		}
		if ok {
			return func() { f.Close() }, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("another ss process is renewing this device's certificate")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
