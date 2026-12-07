package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

type fakeObsidian struct {
	running, known, stuck bool
	quits, registers      int
	opened                string
	log                   []string
}

func (f *fakeObsidian) Running() bool { return f.running }
func (f *fakeObsidian) Quit() error {
	f.quits++
	f.log = append(f.log, "quit")
	if !f.stuck {
		f.running = false
	}
	return nil
}
func (f *fakeObsidian) Register(string) error {
	if f.running {
		return errors.New("running")
	}
	f.registers++
	f.known = true
	f.log = append(f.log, "register")
	return nil
}
func (f *fakeObsidian) Registered(string) bool { return f.known }
func (f *fakeObsidian) Open(root string) error {
	f.opened = root
	f.log = append(f.log, "open")
	return nil
}

func TestOpenInObsidian(t *testing.T) {
	v := vault.Info{Root: "/v/acme", Engagement: "acme"}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	f := &fakeObsidian{running: true}
	_ = openInObsidian(v, f, true, yes)
	if got := len(f.log); got != 3 || f.log[0] != "quit" || f.log[1] != "register" || f.opened != "/v/acme" {
		t.Fatalf("restart flow: %v", f.log)
	}

	f = &fakeObsidian{running: true}
	_ = openInObsidian(v, f, true, no)
	if f.quits+f.registers != 0 || f.opened != "" {
		t.Fatalf("declined but acted: %+v", f)
	}

	asked := false
	f = &fakeObsidian{running: true}
	_ = openInObsidian(v, f, false, func(string) bool { asked = true; return true })
	if asked || f.quits != 0 || f.opened != "" {
		t.Fatalf("acted without a person to ask: %+v", f)
	}

	asked = false
	f = &fakeObsidian{running: true, known: true}
	_ = openInObsidian(v, f, true, func(string) bool { asked = true; return true })
	if asked || f.quits != 0 || f.opened != "/v/acme" {
		t.Fatalf("known vault: asked=%v %+v", asked, f)
	}

	f = &fakeObsidian{}
	_ = openInObsidian(v, f, true, no)
	if f.registers != 1 || f.opened != "/v/acme" {
		t.Fatalf("closed: %+v", f)
	}
}

func TestOpenInObsidianQuitStuck(t *testing.T) {
	old := obsidianQuitWait
	obsidianQuitWait = 600 * time.Millisecond
	defer func() { obsidianQuitWait = old }()
	f := &fakeObsidian{running: true, stuck: true}
	_ = openInObsidian(vault.Info{Root: "/v/acme", Engagement: "acme"}, f, true, func(string) bool { return true })
	if f.registers != 0 || f.opened != "" {
		t.Fatalf("registered while Obsidian still running: %+v", f)
	}
}
