package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

const (
	agentsDir    = "agents"
	waitDir      = "inbox.wait"
	claudeWaitS  = 28800
	queueTimeout = 10 * time.Second
)

var shellNames = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "fish": true, "ksh": true}

type hookParents struct{ parent, grand int }

func currentParents() hookParents {
	p := os.Getppid()
	g, _, _ := procInfo(p)
	return hookParents{parent: p, grand: g}
}

func (h hookParents) alive() bool {
	if os.Getppid() != h.parent || h.parent <= 1 {
		return false
	}
	if h.grand == 0 {
		return true
	}
	g, _, ok := procInfo(h.parent)
	return ok && g == h.grand
}

func agentPid() int {
	p := os.Getppid()
	if g, name, ok := procInfo(p); ok && shellNames[strings.TrimPrefix(name, "-")] && g > 1 {
		return g
	}
	return p
}

func pidAlive(pid int) bool {
	_, _, ok := procInfo(pid)
	return ok
}

type agentRecord struct {
	PID     int       `json:"pid"`
	State   string    `json:"state"`
	Updated time.Time `json:"updated"`
}

func agentRecordPath(root, consumer string) string {
	return filepath.Join(root, inbox.StateDir, agentsDir, consumer+".json")
}

func writeAgentRecord(root, consumer, state string, now time.Time) {
	pid := agentPid()
	if pid <= 1 {
		return
	}
	b, _ := json.Marshal(agentRecord{PID: pid, State: state, Updated: now.UTC()})
	_ = filelock.WriteFile(agentRecordPath(root, consumer), b, 0o600)
}

func runInboxWait(args []string, stdin io.Reader, stderr io.Writer, poll, limit time.Duration) (code int) {
	defer func() {
		if recover() != nil {
			code = 0
		}
	}()
	fs := flag.NewFlagSet("ss inbox", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	agent := fs.String("hook", "", "")
	vaultFlag := fs.String("vault", "", "")
	fs.Bool("wait", false, "")
	if parseArgs(fs, args) != nil || *agent != "claude" {
		return 0
	}
	in, err := readHookInput(stdin)
	if err != nil {
		return 0
	}
	consumer := inbox.ConsumerName(*agent + "-" + in.SessionID)
	if consumer == "" {
		return 0
	}
	var login *config.Profile
	p, _, perr := config.LoadProfile()
	if perr == nil {
		login = &p
	}
	v, err := vault.Load(firstNonEmpty(*vaultFlag, os.Getenv("SS_VAULT"), in.Cwd, "."), login)
	if err != nil {
		return 0
	}
	root := v.Root
	d := filepath.Join(root, inbox.StateDir, waitDir)
	if os.MkdirAll(d, 0o700) != nil {
		return 0
	}
	f, ok, err := filelock.TryLock(filepath.Join(d, consumer+".lock"))
	if err != nil || !ok {
		return 0
	}
	defer f.Close()
	parents := currentParents()
	self := inbox.Self{Operator: v.Operator, Device: p.Device, Agent: *agent}
	items := filepath.Join(root, inbox.StateDir, inbox.ItemsFile)
	var lastSize int64 = -1
	var lastMod time.Time
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(poll) {
		if !parents.alive() {
			return 0
		}
		st, err := os.Stat(items)
		if err != nil || (st.Size() == lastSize && st.ModTime().Equal(lastMod)) {
			continue
		}
		lastSize, lastMod = st.Size(), st.ModTime()
		got, err := inbox.Claim(root, consumer, func(cur int64, ok bool, _ int64) []inbox.Item {
			if !ok {
				return nil
			}
			return inbox.ReadAfter(root, cur)
		})
		if err != nil || len(got) == 0 {
			continue
		}
		wake, seen := inbox.WakeText(got, self)
		if len(seen) > 0 {
			_, _ = inbox.MarkRead(root, func(it inbox.Item) bool { return seen[it.ID] })
		}
		if wake != "" {
			fmt.Fprintln(stderr, wake)
			return 2
		}
	}
	return 0
}

func queueCodexWakes(ctx context.Context, root, operator string, logf func(string, ...any)) {
	if os.Getenv("SS_NO_CODEX_QUEUE") != "" || os.Getenv("SS_CODEX_QUEUE") == "0" {
		return
	}
	ents, err := os.ReadDir(filepath.Join(root, inbox.StateDir, agentsDir))
	if err != nil {
		return
	}
	codex, err := exec.LookPath("codex")
	if err != nil {
		return
	}
	p, _, _ := config.LoadProfile()
	self := inbox.Self{Operator: firstNonEmpty(operator, p.Operator), Device: p.Device, Agent: "codex"}
	for _, e := range ents {
		consumer, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !strings.HasPrefix(consumer, "codex-") || inbox.ConsumerName(consumer) != consumer {
			continue
		}
		path := agentRecordPath(root, consumer)
		b, err := os.ReadFile(path)
		var rec agentRecord
		if err != nil || json.Unmarshal(b, &rec) != nil {
			continue
		}
		if !pidAlive(rec.PID) {
			_ = os.Remove(path)
			continue
		}
		if rec.State != "idle" {
			continue
		}
		got, err := inbox.Claim(root, consumer, func(cur int64, ok bool, _ int64) []inbox.Item {
			if !ok {
				return nil
			}
			return inbox.ReadAfter(root, cur)
		})
		if err != nil || len(got) == 0 {
			continue
		}
		wake, seen := inbox.WakeText(got, self)
		if wake == "" {
			_, _ = inbox.MarkRead(root, func(it inbox.Item) bool { return seen[it.ID] })
			continue
		}
		thread := strings.TrimPrefix(consumer, "codex-")
		qctx, cancel := context.WithTimeout(ctx, queueTimeout)
		out, err := exec.CommandContext(qctx, codex, "queue", "--thread", thread, "--message", wake).CombinedOutput()
		cancel()
		if err != nil {
			_ = inbox.SetCursor(root, consumer, minID(got)-1)
			logf("broadcasts: couldn't wake Codex session %s with codex queue: %s", thread, firstLine(string(out), err.Error()))
			continue
		}
		_, _ = inbox.MarkRead(root, func(it inbox.Item) bool { return seen[it.ID] })
		rec.State = "busy"
		if nb, err := json.Marshal(rec); err == nil {
			_ = os.WriteFile(path, nb, 0o600)
		}
	}
}

func minID(items []inbox.Item) int64 {
	m := items[0].ID
	for _, it := range items[1:] {
		m = min(m, it.ID)
	}
	return m
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	l, _, _ := strings.Cut(s, "\n")
	return l
}
