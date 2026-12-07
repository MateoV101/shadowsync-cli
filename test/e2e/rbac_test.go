package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
)

var tmpPassword = regexp.MustCompile(`(?m)^[a-z2-7]{24}$`)

func firstDeviceCode(t *testing.T, h *Harness, name, out string) string {
	t.Helper()
	tmp := tmpPassword.FindString(out)
	if tmp == "" {
		t.Fatalf("no temporary password in user create output:\n%s", out)
	}
	u := signInFirstTime(t, h, name, tmp)
	return u.want(201, "POST", "me/enroll-codes", map[string]any{"device_name": name + "-box"})["code"].(string)
}

func rbacWorld(t *testing.T) (h *Harness, admin, lead, bob, rita *ssEnv, ritaRoot string) {
	t.Helper()
	h = Start(t, Options{EnrollRate: 200})
	con := h.adminConsole()

	adminCode := con.want(201, "POST", "me/enroll-codes", map[string]any{"device_name": "admin-box"})["code"].(string)
	admin = h.machine(t)
	admin.ok(admin.home, nil, "login", h.EnrollURL, adminCode)

	newUser := func(name string) string {
		return firstDeviceCode(t, h, name, admin.ok(admin.home, nil, "user", "create", name))
	}
	leadCode := newUser("lead")
	lead = h.machine(t)
	lead.ok(lead.home, nil, "login", h.EnrollURL, leadCode)

	if out := lead.ok(lead.home, nil, "eng", "create", "acme"); !strings.Contains(out, "you are its owner") {
		t.Fatalf("eng create:\n%s", out)
	}
	admin.ok(admin.home, nil, "team", "create", "red")
	bobCode := newUser("bob")
	if out := admin.ok(admin.home, nil, "eng", "user", "add", "bob", "--eng", "acme"); !strings.Contains(out, "bob is now operator on acme") {
		t.Fatalf("eng user add:\n%s", out)
	}
	ritaCode := newUser("rita")
	admin.ok(admin.home, nil, "team", "add", "red", "rita")

	bob, rita = h.machine(t), h.machine(t)
	lead.ok(lead.home, nil, "open", "acme", "--no-launch")
	bob.join(bobCode)
	rita.ok(rita.home, nil, "login", h.EnrollURL, ritaCode)
	ritaRoot = filepath.Join(rita.home, "acme")
	return
}

func TestRBACMatrix(t *testing.T) {
	h, admin, lead, bob, rita, ritaRoot := rbacWorld(t)
	leadRoot := filepath.Join(lead.home, "acme")
	bobRoot := filepath.Join(bob.home, "acme")

	if out := lead.ok(leadRoot, nil, "team"); !strings.Contains(out, "(you're the owner: fill it in)") || strings.Contains(out, "Read the file") {
		t.Fatalf("owner's ss team:\n%s", out)
	}
	if out := bob.ok(bobRoot, nil, "team"); !strings.Contains(out, "(engagement owner: fill it in)") {
		t.Fatalf("operator's ss team:\n%s", out)
	}
	rita.fails(rita.home, nil, "not on engagement", "open", "acme", "--no-launch")
	lead.ok(leadRoot, nil, "eng", "team", "add", "red", "--role", "viewer")
	out := rita.ok(rita.home, nil, "open", "acme", "--no-launch")
	if !strings.Contains(out, "viewer") {
		t.Fatalf("viewer init:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(ritaRoot, "operators/rita")); err == nil {
		t.Fatal("viewer got a personal folder")
	}
	out = lead.ok(leadRoot, nil, "eng", "members")
	if !strings.Contains(out, "rita") || !strings.Contains(out, "@red") || !strings.Contains(out, "Teams on acme") {
		t.Fatalf("members:\n%s", out)
	}

	lead.fails(leadRoot, nil, "not allowed", "user", "create", "mallory")
	lead.fails(leadRoot, nil, "not allowed", "team", "create", "blue")
	lead.fails(leadRoot, nil, "not allowed", "team", "add", "red", "lead")
	lead.fails(leadRoot, nil, "unknown option --owner", "eng", "create", "other", "--owner", "bob")
	lead.fails(leadRoot, nil, "teams can only grant", "eng", "team", "add", "red", "--role", "owner")
	lead.fails(leadRoot, nil, "unknown operator", "eng", "user", "add", "mallory")
	admin.ok(admin.home, nil, "eng", "create", "globex")
	lead.fails(leadRoot, nil, "not allowed", "eng", "user", "add", "bob", "--eng", "globex")

	bob.ok(bobRoot, nil, "eng", "create", "bob-lab")
	if role, _ := h.Role(ctx, "bob-lab", "bob"); role != "lead" {
		t.Fatalf("bob's own engagement: role %q", role)
	}

	bob.fails(bobRoot, nil, "not allowed", "eng", "user", "add", "rita")
	rita.fails(ritaRoot, nil, "not allowed", "eng", "user", "add", "bob", "--role", "owner")

	admin.fails(admin.home, nil, "already exists", "user", "create", "bob")

	if out := lead.ok(leadRoot, nil, "eng", "user", "add", "bob", "--role", "owner"); !strings.Contains(out, "bob is now owner") {
		t.Fatalf("owner label:\n%s", out)
	}
	lead.ok(leadRoot, nil, "eng", "user", "add", "lead", "--role", "operator")
	bob.fails(bobRoot, nil, "at least one owner", "eng", "user", "rm", "bob", "--yes")

	must(t, os.MkdirAll(filepath.Join(ritaRoot, "facts/assets/hosts"), 0o755))
	must(t, os.WriteFile(filepath.Join(ritaRoot, "facts/assets/hosts/10.0.0.9.md"), []byte("x"), 0o644))
	out = rita.ok(ritaRoot, nil, "sync")
	if !strings.Contains(out, "reverted 1") {
		t.Fatalf("viewer write not reverted:\n%s", out)
	}
	creds, err := client.Login(ctx, h.EnrollURL, h.CreateEnrollCode(t, "rita"))
	must(t, err)
	rc, err := client.New(h.APIURL, creds)
	must(t, err)
	_, err = rc.Put(ctx, "acme", "facts/assets/hosts/10.0.0.9.md", []byte("x"), client.PutOptions{})
	wantStatus(t, err, 403, "viewer put")

	if _, err := rita.stdin(ritaRoot, claudePayload(ritaRoot, "nmap 10.0.0.9", "x"), nil, "hook", "claude", "--vault", ritaRoot); err != nil {
		t.Fatal(err)
	}
	if logs, _ := filepath.Glob(filepath.Join(ritaRoot, "operators/rita/collected/raw/log/*")); len(logs) != 0 {
		t.Fatal("viewer hook wrote a log")
	}
	rec := fakeAgent(t, rita, "claude")
	rita.ok(ritaRoot, nil, "claude", "--no-sync")
	sb, _ := os.ReadFile(filepath.Join(ritaRoot, ".claude/settings.json"))
	if strings.Contains(string(sb), " hook claude") {
		t.Fatalf("viewer got a logging hook: %s", sb)
	}
	if !strings.Contains(string(sb), " inbox --hook claude") {
		t.Fatalf("viewer should still receive team broadcasts: %s", sb)
	}
	if b, _ := os.ReadFile(rec); !strings.Contains(string(b), "READ-ONLY") {
		t.Fatal("viewer prompt doesn't say read-only")
	}

	bob.ok(bobRoot, nil, "eng", "user", "add", "rita", "--role", "operator")
	rita.ok(ritaRoot, nil, "claude", "--no-sync")
	if b, _ := os.ReadFile(rec); strings.Contains(string(b), "READ-ONLY") || !strings.Contains(string(b), "operators/rita/collected/raw/<tool>/") {
		t.Fatalf("operator rita's instructions: %s", b)
	}

	out = bob.ok(bobRoot, nil, "eng", "user", "remove", "rita", "-y")
	if !strings.Contains(out, "still has viewer access through a team") {
		t.Fatalf("rm note:\n%s", out)
	}

	con := h.consoleClient()
	if code, _ := con.login("admin", newPW); code != 200 {
		t.Fatal("console login")
	}
	con.want(200, "POST", "users/rita/revoke", map[string]any{})
	if role, _ := h.Role(ctx, "acme", "rita"); role != "" {
		t.Fatalf("revoked rita still %q via team", role)
	}

	out = admin.ok(admin.home, nil, "team", "list")
	if !strings.Contains(out, "@red") || !strings.Contains(out, "acme (viewer)") {
		t.Fatalf("team list:\n%s", out)
	}
	if out := admin.ok(admin.home, nil, "eng", "team", "remove", "red", "--eng", "acme", "--yes"); !strings.Contains(out, "Removed @red from acme") {
		t.Fatalf("eng team rm:\n%s", out)
	}
	if out := admin.ok(admin.home, nil, "eng", "members", "--eng", "acme"); strings.Contains(out, "@red") {
		t.Fatalf("team still attached:\n%s", out)
	}
	admin.ok(admin.home, nil, "user", "create", "dana", "--admin")
	if u, err := h.GetConsoleUser(ctx, "dana"); err != nil || !u.Admin || !u.MustChange {
		t.Fatalf("user create --admin: %+v %v", u, err)
	}
	out = admin.ok(admin.home, nil, "eng", "list")
	if !strings.Contains(out, "acme") || !strings.Contains(out, "globex") {
		t.Fatalf("admin eng list:\n%s", out)
	}
	out = bob.ok(bobRoot, nil, "eng", "list")
	if strings.Contains(out, "globex") || !strings.Contains(out, "acme") || !strings.Contains(out, "bob-lab") {
		t.Fatalf("bob's engagements:\n%s", out)
	}

	rows := h.auditRows(t)
	for _, want := range []string{"create-user", "create-team", "set-member"} {
		if !strings.Contains(rows, want) {
			t.Errorf("audit lacks %s", want)
		}
	}
}

func (h *Harness) auditRows(t *testing.T) string {
	t.Helper()
	rows, err := h.RecentAudit(ctx, 1000)
	must(t, err)
	b, _ := json.Marshal(rows)
	return string(b)
}
