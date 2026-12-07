package cli

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
)

func TestLoginErrorMessages(t *testing.T) {
	for code, want := range map[string]string{
		client.CodeEnrollExpired: "has expired",
		client.CodeEnrollUsed:    "already used",
		client.CodeEnrollRevoked: "cancelled",
		client.CodeEnrollInvalid: "isn't valid",
		client.CodeRateLimited:   "too many login attempts",
		client.CodeNotDeviceCode: "only accepts device codes",
	} {
		err := loginError(&client.APIError{Status: 401, Code: code, Message: "x"})
		var he hinter
		if !strings.Contains(err.Error(), want) || !errors.As(err, &he) {
			t.Errorf("%s: %v", code, err)
			continue
		}
		hints := strings.Join(he.Hints(), " ")
		if code != client.CodeRateLimited && !strings.Contains(hints, "Account → Devices → Add device") {
			t.Errorf("%s: hints %q", code, hints)
		}
	}
	if err := loginError(client.ErrMalformedCode); !strings.Contains(err.Error(), "isn't a complete device code") {
		t.Error(err)
	}
	if err := loginError(client.ErrPinMismatch); !strings.Contains(err.Error(), "doesn't match") {
		t.Error(err)
	}
}

func TestLoginErrorUnreachable(t *testing.T) {
	post := func(err error) error { return &url.Error{Op: "Post", URL: "https://127.0.0.1:8444/v1/login", Err: err} }
	for _, err := range []error{
		post(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}),
		post(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "ss.example", IsNotFound: true}}),
		post(context.DeadlineExceeded),
	} {
		got := loginError(err)
		var he hinter
		if got.Error() != "can't reach 127.0.0.1:8444 (the enrollment port). Check the VPN or firewall, or give the full URL with the port." ||
			!errors.As(got, &he) || !strings.Contains(strings.Join(he.Hints(), " "), "#server-unreachable-or-a-certificate-error") {
			t.Errorf("%v: %v", err, got)
		}
	}
	for _, err := range []error{
		post(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}),
		post(&net.OpError{Op: "remote error", Net: "tcp", Err: errors.New("tls: bad certificate")}),
		&client.APIError{Status: 500, Message: "boom"},
	} {
		if got := loginError(err); !strings.HasPrefix(got.Error(), "login failed: ") {
			t.Errorf("%v: %v", err, got)
		}
	}
}

func certWith(t *testing.T, notBefore, notAfter time.Time) string {
	t.Helper()
	k := selfSigned(t)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "x"}, NotBefore: notBefore, NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, k.Leaf.PublicKey, k.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestNeedsRenewalAtHalfLife(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		nb, na time.Time
		want   bool
	}{
		{now.Add(-time.Hour), now.Add(7 * 24 * time.Hour), false},
		{now.Add(-4 * 24 * time.Hour), now.Add(3 * 24 * time.Hour), true},
		{now.Add(-8 * 24 * time.Hour), now.Add(-24 * time.Hour), true},
	} {
		if got := needsRenewal(certWith(t, c.nb, c.na)); got != c.want {
			t.Errorf("valid %s..%s: needsRenewal = %v", c.nb.Format(time.DateTime), c.na.Format(time.DateTime), got)
		}
	}
	if !needsRenewal("") {
		t.Error("no certificate must renew")
	}
}

func TestRenewPastGraceNeedsRelink(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	old := certWith(t, time.Now().Add(-130*24*time.Hour), time.Now().Add(-121*24*time.Hour))
	p := config.Profile{PublicURL: "https://ss.example.com:8444", APIURL: "https://127.0.0.1:1", Operator: "alice", Device: "d1"}
	creds := client.Credentials{Operator: "alice", Device: "d1", CertPEM: old, KeyPEM: "k", CAPEM: "c"}
	if err := config.SaveProfile(p, creds); err != nil {
		t.Fatal(err)
	}
	_, _, err := renewDevice(context.Background(), p, creds)
	var he hinter
	if !errors.Is(err, errNeedsRelink) || !errors.As(err, &he) ||
		!strings.Contains(err.Error(), "This device needs to be re-linked to ShadowSync") ||
		!strings.Contains(strings.Join(he.Hints(), " "), "Account → Devices → Add device") ||
		!strings.Contains(strings.Join(he.Hints(), " "), "ss login ss.example.com <code>") {
		t.Fatalf("past grace: %v", err)
	}
	saved, _, err := config.LoadProfile()
	if err != nil || saved.Relink == "" {
		t.Fatalf("relink not remembered: %+v %v", saved, err)
	}
	if _, _, err := connect(context.Background()); !errors.Is(err, errNeedsRelink) {
		t.Fatalf("connect after relink: %v", err)
	}
	if !strings.Contains(deviceStatus(saved, old), "needs re-linking") {
		t.Fatal("device status")
	}

	if err := config.SaveProfile(p, creds); err != nil {
		t.Fatal(err)
	}
	if fresh, _, _ := config.LoadProfile(); fresh.Relink != "" {
		t.Fatal("relink survived a new login")
	}
}

func TestRenewExpiredUnreachableIsRetryable(t *testing.T) {
	t.Setenv("SS_HOME", t.TempDir())
	recent := certWith(t, time.Now().Add(-8*24*time.Hour), time.Now().Add(-24*time.Hour))
	ca := certWith(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	p := config.Profile{PublicURL: "https://127.0.0.1:1", APIURL: "https://127.0.0.1:1", Device: "d1"}
	_, _, err := renewDevice(context.Background(), p, client.Credentials{Device: "d1", CertPEM: recent, CAPEM: ca, KeyPEM: "x"})
	if err == nil || errors.Is(err, errNeedsRelink) {
		t.Fatalf("unreachable server: %v", err)
	}
}
