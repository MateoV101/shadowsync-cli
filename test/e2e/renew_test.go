//go:build unix

package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func readCert(t *testing.T, m *ssEnv) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(m.home, "ss", "cert.pem"))
	must(t, err)
	return string(b)
}

func startDaemon(t *testing.T, m *ssEnv, root string, extra ...string) (*exec.Cmd, *syncBuffer) {
	t.Helper()
	cmd := exec.Command(ssBinary(t), "sync", "--watch", "--interval", "500ms")
	cmd.Dir = root
	cmd.Env = append(append([]string{}, m.env...), extra...)
	out := &syncBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	must(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	return cmd, out
}

func TestDaemonRenewsCertificateByItself(t *testing.T) {
	h, _, code := cliEngagementOn(t, Start(t, Options{EnrollRate: 100, ClientTTL: 4 * time.Minute}))
	m := h.machine(t)
	m.join(code)
	root := filepath.Join(m.home, "acme")
	h.Advance(8 * 24 * time.Hour)
	_, out := startDaemon(t, m, root, "SS_CERT_CHECK_INTERVAL=1s")
	first := readCert(t, m)
	changes := 0
	for deadline := time.Now().Add(30 * time.Second); changes < 2 && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if c := readCert(t, m); c != first {
			first, changes = c, changes+1
		}
	}
	if changes < 2 {
		t.Fatalf("daemon renewed %d times in 30s; log:\n%s", changes, out.String())
	}
	if !strings.Contains(out.String(), "renewed this device's certificate") {
		t.Fatalf("no renewal in sync.log:\n%s", out.String())
	}
	if o := m.ok(m.home, nil, "whoami"); !strings.HasPrefix(o, "alice") {
		t.Fatalf("whoami with the daemon's certificate:\n%s", o)
	}
}

func TestExpiredCertificateRenewsInGrace(t *testing.T) {
	h, _, code := cliEngagementOn(t, Start(t, Options{EnrollRate: 100, ClientTTL: 3 * time.Second}))
	m := h.machine(t)
	m.join(code)
	time.Sleep(4 * time.Second)
	expired := readCert(t, m)
	if o := m.ok(m.home, nil, "whoami"); !strings.HasPrefix(o, "alice") {
		t.Fatalf("whoami after expiry:\n%s", o)
	}
	if readCert(t, m) == expired {
		t.Fatal("expired certificate not renewed")
	}
}

func TestPastGraceNeedsRelink(t *testing.T) {
	h, _, code := cliEngagementOn(t, Start(t, Options{EnrollRate: 100, ClientTTL: 3 * time.Second}))
	m := h.machine(t)
	m.join(code)
	root := filepath.Join(m.home, "acme")
	time.Sleep(4 * time.Second)
	h.Advance(121 * 24 * time.Hour)
	const relink = "This device needs to be re-linked to ShadowSync"
	m.fails(m.home, nil, relink, "whoami")
	out, _ := m.run(m.home, nil, "whoami")
	for _, want := range []string{"Account → Devices → Add device", "ss login 127.0.0.1:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("whoami: no %q:\n%s", want, out)
		}
	}
	m.fails(root, nil, relink, "sync")
	if s := m.ok(root, nil, "status"); !strings.Contains(s, "needs re-linking") {
		t.Fatalf("status:\n%s", s)
	}
	rec := fakeAgent(t, m, "claude")
	if s := m.ok(root, nil, "claude", "--no-sync"); !strings.Contains(s, relink) {
		t.Fatalf("launcher:\n%s", s)
	}
	if _, err := os.Stat(rec); err != nil {
		t.Fatal("the agent must still start (offline)")
	}

	cmd, log := startDaemon(t, m, root)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("daemon kept running:\n%s", log.String())
	}
	if n := strings.Count(log.String(), relink); n != 1 {
		t.Fatalf("daemon said it %d times:\n%s", n, log.String())
	}

	m.ok(m.home, nil, "login", h.EnrollURL, h.CreateEnrollCode(t, "alice"))
	if s := m.ok(m.home, nil, "whoami"); !strings.HasPrefix(s, "alice") {
		t.Fatalf("after re-linking:\n%s", s)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
