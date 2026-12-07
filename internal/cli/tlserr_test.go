package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "device"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k, Leaf: leaf}
}

func TestIsTLSAuthErrRealHandshake(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS13,
		VerifyPeerCertificate: func([][]byte, [][]*x509.Certificate) error { return errors.New("revoked device") }}
	srv.StartTLS()
	defer srv.Close()
	hc := srv.Client()
	hc.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{selfSigned(t)}
	resp, err := hc.Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("handshake with a refused certificate succeeded")
	}
	if !isTLSAuthErr(err) {
		t.Fatalf("not recognised as a certificate rejection: %v (%T)", err, err)
	}
}

func TestIsTLSAuthErr(t *testing.T) {
	remote := func(a tls.AlertError) error {

		return &url.Error{Op: "Get", URL: "https://h", Err: &net.OpError{Op: "remote error", Err: errors.New(a.Error())}}
	}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{remote(42), true},
		{remote(45), true},
		{remote(46), true},
		{remote(48), true},
		{remote(44), false},
		{remote(116), false},
		{remote(40), false},
		{fmt.Errorf("handshake: %w", tls.AlertError(45)), true},
		{fmt.Errorf("handshake: %w", tls.AlertError(40)), false},
		{&url.Error{Err: &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}}, true},
		{&url.Error{Err: &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}}, true},
		{&url.Error{Err: &tls.CertificateVerificationError{Err: x509.HostnameError{Host: "x"}}}, false},
		{&net.OpError{Op: "dial", Err: errors.New("connection refused")}, false},
		{errors.New("unknown engagement"), false},
		{nil, false},
	} {
		if got := isTLSAuthErr(c.err); got != c.want {
			t.Errorf("isTLSAuthErr(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
