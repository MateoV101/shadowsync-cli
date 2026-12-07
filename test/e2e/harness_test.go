package e2e

import (
	"context"
	"testing"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-server/testserver"
)

type Harness struct {
	t *testing.T
	*testserver.Server
	Admin *client.Client
}

type Options = testserver.Options

func Start(t *testing.T, o Options) *Harness {
	t.Helper()
	h := &Harness{t: t, Server: testserver.Start(t, o)}
	h.Admin = h.LoginCode(h.AdminCode)
	return h
}

func (h *Harness) LoginCode(code string) *client.Client {
	h.t.Helper()
	creds, err := client.Login(context.Background(), h.EnrollURL, code)
	if err != nil {
		h.t.Fatalf("login: %v", err)
	}
	c, err := client.New(h.APIURL, creds)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *Harness) Engagement(eng string, operators ...string) (lead *client.Client, ops map[string]*client.Client) {
	h.t.Helper()
	ctx := context.Background()
	lead = h.LoginCode(h.CreateEnrollCode(h.t, "lead"))
	must(h.t, lead.CreateEngagement(ctx, eng))
	ops = map[string]*client.Client{}
	for _, op := range operators {
		ops[op] = h.AddMember(lead, eng, op)
	}
	return lead, ops
}

func (h *Harness) AddMember(by *client.Client, eng, op string) *client.Client {
	h.t.Helper()
	code := h.CreateEnrollCode(h.t, op)
	must(h.t, by.SetMember(context.Background(), eng, op, "operator"))
	return h.LoginCode(code)
}

func (h *Harness) NewDevice(self *client.Client) *client.Client {
	h.t.Helper()
	return h.LoginCode(h.CreateEnrollCode(h.t, self.Credentials().Operator))
}

func (h *Harness) ownedEngagement(t *testing.T, eng, owner string) {
	t.Helper()
	must(t, h.CreateEngagementBy(context.Background(), eng, owner))
	must(t, h.SetMember(context.Background(), eng, owner, "lead"))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantStatus(t *testing.T, err error, code int, what string) {
	t.Helper()
	if got := client.StatusOf(err); got != code {
		t.Fatalf("%s: got status %d (%v), want %d", what, got, err, code)
	}
}
