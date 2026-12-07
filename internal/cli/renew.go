package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"

	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

var errNeedsRelink = errors.New("this device needs to be re-linked")

type relinkError struct{ server, reason string }

func relinkErr(p config.Profile) error {
	return &relinkError{server: serverName(p.PublicURL), reason: p.Relink}
}

func (e *relinkError) Error() string {
	msg := "This device needs to be re-linked to ShadowSync"
	if e.reason != "" {
		msg += " (" + e.reason + ")"
	}
	return msg + "."
}

func (e *relinkError) Hints() []string {
	server := firstNonEmpty(e.server, "<server>")
	return []string{"Create a device code in the web console (" + addDevice + "), then run:", "  ss login " + server + " <code>"}
}

func (e *relinkError) Is(target error) bool { return target == errNeedsRelink }

func certTimes(certPEM string) (notBefore, notAfter time.Time, ok bool) {
	c, err := client.ParseCertPEM([]byte(certPEM))
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	return c.NotBefore, c.NotAfter, true
}

func needsRenewal(certPEM string) bool {
	nb, na, ok := certTimes(certPEM)
	return !ok || time.Until(na) < na.Sub(nb)/2
}

func certValid(certPEM string) bool {
	_, na, ok := certTimes(certPEM)
	return ok && time.Now().Before(na)
}

func connect(ctx context.Context) (*client.Client, config.Profile, error) {
	if err := ensureLogin(ctx, "", ""); err != nil {
		return nil, config.Profile{}, err
	}
	p, creds, err := config.LoadProfile()
	if err != nil {
		return nil, p, err
	}
	if p.Relink != "" {
		return nil, p, relinkErr(p)
	}
	if needsRenewal(creds.CertPEM) {
		np, n, rerr := renewDevice(ctx, p, creds)
		switch {
		case rerr == nil:
			p, creds = np, n
		case certValid(creds.CertPEM) && !errors.Is(rerr, errNeedsRelink):

		default:
			return nil, p, rerr
		}
	}
	c, err := client.New(p.APIURL, creds)
	if err != nil {
		return nil, p, err
	}
	c.OnAuthFailure(func(ctx context.Context, rejected client.Credentials) (client.Credentials, error) {
		_, n, err := renewDevice(ctx, p, rejected)
		return n, err
	})
	return c, p, nil
}

func renewDevice(ctx context.Context, p config.Profile, cur client.Credentials) (config.Profile, client.Credentials, error) {
	unlock, err := config.LockRenewal(ctx)
	if err != nil {
		return p, cur, err
	}
	defer unlock()
	if dp, dc, err := config.LoadProfile(); err == nil && dp.Device == p.Device {
		if dp.Relink != "" {
			return dp, dc, relinkErr(dp)
		}
		if dc.CertPEM != cur.CertPEM && certValid(dc.CertPEM) && !needsRenewal(dc.CertPEM) {
			return dp, dc, nil
		}
		p = dp
	}
	n, err := renewCert(ctx, p, cur)
	if err != nil {
		if reason := relinkReason(err); reason != "" {
			p.Relink = reason
			_ = config.SaveProfile(p, cur)
			return p, cur, relinkErr(p)
		}
		return p, cur, err
	}
	return p, n, config.SaveProfile(p, n)
}

func renewCert(ctx context.Context, p config.Profile, cur client.Credentials) (client.Credentials, error) {
	_, na, ok := certTimes(cur.CertPEM)
	if !ok {
		return cur, errPastGrace
	}
	if time.Now().Before(na) {
		c, err := client.New(p.APIURL, cur)
		if err != nil {
			return cur, err
		}
		n, err := c.Renew(ctx)
		if err == nil || !client.IsCertRejected(err) {
			return n, err
		}

		n, xerr := client.RenewExpired(ctx, p.PublicURL, cur)
		if client.CodeOf(xerr) == client.CodeCertNotExpired {

			return cur, fmt.Errorf("%w: %w", errRefused, err)
		}
		return n, xerr
	}
	if time.Since(na) > client.RenewGrace {
		return cur, errPastGrace
	}
	return client.RenewExpired(ctx, p.PublicURL, cur)
}

var (
	errPastGrace = errors.New("certificate expired past the grace window")
	errRefused   = errors.New("the server no longer accepts this device's certificate")
)

func relinkReason(err error) string {
	switch {
	case errors.Is(err, errPastGrace), client.CodeOf(err) == client.CodeRenewWindowPassed:
		return fmt.Sprintf("its certificate expired more than %d days ago", int(client.RenewGrace/(24*time.Hour)))
	case client.CodeOf(err) == client.CodeDeviceRevoked:
		return "it was removed from your account"
	case errors.Is(err, errRefused):
		return "the server no longer accepts it: it was revoked or replaced"
	case client.CodeOf(err) == client.CodeCertReplaced:
		return "a newer certificate was issued for it elsewhere"
	}
	return ""
}

func deviceStatus(p config.Profile, certPEM string) string {
	if p.Relink != "" {
		return "needs re-linking"
	}
	_, na, ok := certTimes(certPEM)
	switch {
	case !ok:
		return "no certificate"
	case !time.Now().Before(na):
		return "certificate expired " + na.Local().Format("2 Jan 2006 15:04") + ": renewing…"
	case needsRenewal(certPEM):
		return "renewing… (certificate valid until " + na.Local().Format("2 Jan 2006 15:04") + ")"
	}
	return "certificate renews automatically, valid until " + na.Local().Format("2 Jan 2006 15:04")
}

func deviceKeyNeedles() [][]byte {
	_, c, err := config.LoadProfile()
	if err != nil {
		return nil
	}
	return vaultsync.SecretNeedles(c.KeyPEM)
}
