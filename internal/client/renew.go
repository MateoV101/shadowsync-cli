package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	CodeCertNotExpired    = "cert_not_expired"
	CodeRenewWindowPassed = "renew_window_passed"
	CodeDeviceRevoked     = "device_revoked"
	CodeCertReplaced      = "cert_replaced"
)

const RenewGrace = 120 * 24 * time.Hour

func RenewExpired(ctx context.Context, publicURL string, c Credentials) (Credentials, error) {
	ca, err := ParseCertPEM([]byte(c.CAPEM))
	if err != nil {
		return Credentials{}, err
	}
	pin := Fingerprint(ca)
	csr, err := CSRForKey([]byte(c.KeyPEM))
	if err != nil {
		return Credentials{}, err
	}
	body, _ := json.Marshal(map[string]string{"cert": c.CertPEM, "csr": string(csr)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(publicURL, "/")+"/v1/renew-expired", bytes.NewReader(body))
	if err != nil {
		return Credentials{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := pinnedHTTP(pin).Do(req)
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
	nca, err := ParseCertPEM([]byte(out.CA))
	if err != nil || Fingerprint(nca) != pin {
		return Credentials{}, ErrPinMismatch
	}
	n := c
	n.CertPEM, n.CAPEM = out.Cert, out.CA
	return n, nil
}

func pinnedHTTP(pin string) *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: identify(&http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyConnection:   func(cs tls.ConnectionState) error { return verifyPinned(cs.PeerCertificates, pin) },
	}})}
}

func IsCertRejected(err error) bool {
	return err != nil && (StatusOf(err) == http.StatusUnauthorized || IsTLSAuthError(err))
}

var tlsAuthAlerts = []tls.AlertError{42, 45, 46, 48}

func IsTLSAuthError(err error) bool {
	if err == nil {
		return false
	}
	var unknownCA x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	if errors.As(err, &unknownCA) || (errors.As(err, &invalid) && invalid.Reason == x509.Expired) {
		return true
	}

	var alert tls.AlertError
	hasAlert := errors.As(err, &alert)
	var op *net.OpError
	remote := errors.As(err, &op) && op.Op == "remote error" && op.Err != nil
	for _, a := range tlsAuthAlerts {
		if (hasAlert && alert == a) || (remote && op.Err.Error() == a.Error()) {
			return true
		}
	}
	return false
}
