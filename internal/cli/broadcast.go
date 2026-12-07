package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/team"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func cmdBroadcast(ctx context.Context, args []string) error {
	fs := newFlags("broadcast")
	kind := fs.String("kind", "note", "")
	sev := fs.String("severity", "info", "")
	fs.StringVar(sev, "sev", "info", "")
	notePath := fs.String("note", "", "")
	fs.StringVar(notePath, "path", "", "")
	agent := fs.String("agent", "", "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	switch {
	case len(pos) == 0:
		return usageError("broadcast", "missing <title>")
	case len(pos) > 2:
		return extraArgs("broadcast", pos[2:])
	}
	plain := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ")
	in := client.BroadcastIn{Kind: strings.ToLower(*kind), Severity: strings.ToLower(*sev), Title: strings.TrimSpace(plain.Replace(pos[0])),
		Agent: strings.ToLower(*agent)}
	if err := in.Validate(); err != nil {
		return usageError("broadcast", err.Error())
	}
	body := ""
	if len(pos) == 2 {
		body = pos[1]
		if body == "-" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
			if err != nil {
				return err
			}
			body = string(b)
		}
	}
	v, err := vaultFromFlag(*vaultFlag)
	if err != nil {
		return err
	}

	in.Body, in.Path = strings.TrimSpace(plain.Replace(body)), vaultRel(v.Root, *notePath)
	if err := in.Validate(); err != nil {
		return usageError("broadcast", err.Error())
	}
	if in.Path != "" && !noteExists(v.Root, in.Path) {
		return hintErr("note not found in the vault: " + in.Path)
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	b, err := c.PostBroadcast(ctx, v.Engagement, in)
	if err != nil {
		return broadcastErr(err, v.Engagement)
	}
	okf("broadcast #%d sent to %s", b.ID, v.Engagement)
	_ = kickSync(v.Root)
	return nil
}

func vaultRel(root, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		if r, ok := relUnder(root, p); ok {
			p = r
		}
	}
	return strings.TrimPrefix(filepath.ToSlash(p), "./")
}

func broadcastErr(err error, eng string) error {
	var ae *client.APIError
	msg := ""
	if errors.As(err, &ae) {
		msg = ae.Message
	}
	switch client.StatusOf(err) {
	case http.StatusNotFound:
		return hintErr("the ShadowSync server doesn't support broadcasts yet (it needs an update)")
	case http.StatusForbidden:
		return hintErr("you can't broadcast on "+eng+": only its operators and owners can (not viewers, or people who aren't on it)", "ss whoami shows your role.")
	case http.StatusTooManyRequests:
		return hintErr("too many broadcasts in a short time: wait a minute and try again")
	case http.StatusLocked:
		return hintErr(eng + " is archived: nothing can be broadcast on it")
	case http.StatusBadRequest:
		return hintErr("the server refused the broadcast: "+msg, "Run ss help broadcast for the rules.")
	}
	return err
}

func cmdInbox(_ context.Context, args []string) error {
	if slices.Contains(args, "--wait") {
		if code := runInboxWait(args, os.Stdin, os.Stderr, time.Second, claudeWaitS*time.Second); code != 0 {
			return &exitError{code: code}
		}
		return nil
	}
	if slices.ContainsFunc(args, func(a string) bool {
		return a == "--hook" || a == "-hook" || strings.HasPrefix(a, "--hook=") || strings.HasPrefix(a, "-hook=")
	}) {
		runInboxHook(args, os.Stdin, os.Stdout)
		return nil
	}
	fs := newFlags("inbox")
	all := fs.Bool("all", false, "")
	asJSON := fs.Bool("json", false, "")
	limit := fs.Int("limit", 20, "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("inbox", fs.Args())
	}
	v, err := vaultFromFlag(*vaultFlag)
	if err != nil {
		return err
	}
	latest := inbox.Latest(v.Root)
	cur, _ := inbox.Cursor(v.Root, inbox.Human)
	cur = max(cur, inbox.ReadMark(v.Root))
	if *all || cur > latest {
		cur = 0
	}
	items := inbox.ReadAfter(v.Root, cur)
	earlier := 0
	if *limit > 0 && len(items) > *limit {
		earlier, items = len(items)-*limit, items[len(items)-*limit:]
	}
	if latest > 0 {
		_ = inbox.SetCursor(v.Root, inbox.Human, latest)
	}
	shown := map[int64]bool{}
	for _, it := range items {
		shown[it.ID] = true
	}
	_, _ = inbox.MarkRead(v.Root, func(it inbox.Item) bool { return shown[it.ID] })
	if *asJSON {
		if items == nil {
			items = []inbox.Item{}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(items)
	}
	if len(items) == 0 {
		m := inbox.State(v.Root)
		switch {
		case m.V != 0 && !m.Supported:
			fmt.Println("No broadcasts: the ShadowSync server doesn't support them yet (it needs an update).")
		case latest == 0 && !vault.SyncRunning(v.Root):
			fmt.Println("None on this machine yet: background sync isn't running (start it with `ss sync --start`).")
		case latest > 0:
			fmt.Println("No new broadcasts.")
			fmt.Println(dim("Earlier ones: ") + accent("ss inbox --all"))
		default:
			fmt.Println("No broadcasts yet.")
		}
		return nil
	}
	p, _, _ := config.LoadProfile()
	printInbox(os.Stdout, items, inbox.Self{Operator: v.Operator, Device: p.Device})
	if earlier > 0 {
		fmt.Println(dim(fmt.Sprintf("%d earlier not shown (--limit, --all)", earlier)))
	}
	return nil
}

func printInbox(w io.Writer, items []inbox.Item, self inbox.Self) {
	for i, it := range items {
		if i > 0 {
			fmt.Fprintln(w)
		}
		who := it.Op
		if it.Agent != "" {
			who += "'s " + it.Agent
		}
		if it.Op == self.Operator {
			who += " (you)"
		}
		sev := it.Sev
		if sev == "high" || sev == "critical" {
			sev = accent(sev)
		}
		meta := []string{it.Kind, sev, who}
		if c := inbox.Clock(it.Time()); c != "" {
			meta = append(meta, c)
		}
		fmt.Fprintf(w, "%s %s\n", accent(fmt.Sprintf("#%d", it.ID)), bold(it.Title))
		fmt.Fprintln(w, "   "+dim(strings.Join(meta, " · ")))
		for l := range strings.SplitSeq(it.Body, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				fmt.Fprintln(w, "   "+l)
			}
		}
		if it.Path != "" {
			fmt.Fprintln(w, "   "+dim("details: ")+it.Path)
		}
	}
}

var briefing = team.Briefing

type hookInput struct {
	SessionID, Event, Source, Cwd string
	StopActive                    bool
}

type stopBlock struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

type hookOutput struct {
	HookSpecificOutput hookContext `json:"hookSpecificOutput"`
}

type hookContext struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

const hookRecent = 24 * time.Hour

func runInboxHook(args []string, stdin io.Reader, stdout io.Writer) {
	defer func() { _ = recover() }()
	out, err := inboxHook(args, stdin, time.Now())
	if err == nil && len(out) > 0 {
		_, _ = stdout.Write(out)
	}
}

func inboxHook(args []string, stdin io.Reader, now time.Time) ([]byte, error) {
	fs := flag.NewFlagSet("ss inbox", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	agent := fs.String("hook", "", "")
	vaultFlag := fs.String("vault", "", "")
	fs.Bool("all", false, "")
	fs.Bool("json", false, "")
	fs.Int("limit", 0, "")
	if err := parseArgs(fs, args); err != nil {
		return nil, err
	}
	if !slices.Contains(client.BroadcastAgents, *agent) {
		return nil, fmt.Errorf("unknown agent %q", *agent)
	}
	in, err := readHookInput(stdin)
	if err != nil {
		return nil, err
	}
	consumer := inbox.ConsumerName(*agent + "-" + in.SessionID)
	if consumer == "" || !validEventName(in.Event) {
		return nil, errors.New("bad hook input")
	}
	var login *config.Profile
	p, _, perr := config.LoadProfile()
	if perr == nil {
		login = &p
	}
	v, err := vault.Load(firstNonEmpty(*vaultFlag, os.Getenv("SS_VAULT"), in.Cwd, "."), login)
	if err != nil {
		return nil, err
	}
	root := v.Root
	self := inbox.Self{Operator: v.Operator, Device: p.Device, Agent: *agent}
	if *agent == "codex" && in.Event == "Stop" {
		return codexStop(root, consumer, self, in, now)
	}
	if *agent == "codex" {
		state := "busy"
		if in.Event == "SessionStart" {
			state = "idle"
		}
		writeAgentRecord(root, consumer, state, now)
	}
	items, err := inbox.Claim(root, consumer, func(cur int64, ok bool, latest int64) []inbox.Item {
		if in.Event != "SessionStart" && ok && cur <= latest {
			return inbox.ReadAfter(root, cur)
		}
		var recent []inbox.Item
		for _, it := range inbox.ReadAfter(root, 0) {
			if t := it.Time(); !t.IsZero() && now.Sub(t) <= hookRecent {
				recent = append(recent, it)
			}
		}
		return recent
	})
	if err != nil {
		return nil, err
	}
	var parts []string
	if in.Event == "SessionStart" && (in.Source == "startup" || in.Source == "clear") {
		if b := strings.TrimSpace(briefing(root, v.Operator, v.Engagement, now)); b != "" {
			parts = append(parts, b)
		}
	}
	r, seen := inbox.RenderSeen(items, self, inbox.MaxRenderItems)
	if r != "" {
		parts = append(parts, r)
	}
	if len(seen) > 0 {
		_, _ = inbox.MarkRead(root, func(it inbox.Item) bool { return seen[it.ID] })
	}
	if len(parts) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err = enc.Encode(hookOutput{HookSpecificOutput: hookContext{HookEventName: in.Event, AdditionalContext: strings.Join(parts, "\n\n")}})
	return buf.Bytes(), err
}

func codexStop(root, consumer string, self inbox.Self, in hookInput, now time.Time) ([]byte, error) {
	if in.StopActive {
		writeAgentRecord(root, consumer, "idle", now)
		return nil, nil
	}
	items, err := inbox.Claim(root, consumer, func(cur int64, ok bool, _ int64) []inbox.Item {
		if !ok {
			return nil
		}
		return inbox.ReadAfter(root, cur)
	})
	if err != nil {
		writeAgentRecord(root, consumer, "idle", now)
		return nil, err
	}
	wake, seen := inbox.WakeText(items, self)
	if len(seen) > 0 {
		_, _ = inbox.MarkRead(root, func(it inbox.Item) bool { return seen[it.ID] })
	}
	if wake == "" {
		writeAgentRecord(root, consumer, "idle", now)
		return nil, nil
	}
	writeAgentRecord(root, consumer, "busy", now)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err = enc.Encode(stopBlock{Decision: "block", Reason: wake})
	return buf.Bytes(), err
}

func validEventName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func readHookInput(r io.Reader) (hookInput, error) {
	defer func() { _, _ = io.Copy(io.Discard, io.LimitReader(r, 32<<20)) }()
	var in hookInput
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return in, errors.New("hook input isn't a JSON object")
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			break
		}
		var dst *string
		switch t {
		case "session_id":
			dst = &in.SessionID
		case "hook_event_name":
			dst = &in.Event
		case "source":
			dst = &in.Source
		case "cwd":
			dst = &in.Cwd
		}
		var val json.RawMessage
		if dec.Decode(&val) != nil {
			break
		}
		if t == "stop_hook_active" {
			_ = json.Unmarshal(val, &in.StopActive)
		}
		if dst != nil {
			var s string
			if json.Unmarshal(val, &s) == nil {
				*dst = s
			}
		}
	}
	if in.SessionID == "" || in.Event == "" {
		return in, errors.New("hook input without session_id or hook_event_name")
	}
	return in, nil
}

func noteExists(root, rel string) bool {
	fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && !fi.IsDir()
}
