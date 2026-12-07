package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

type codexHook struct {
	Event   string
	Command string
	Timeout int
}

const codexHookCommand = `"${SS_BIN:-ss}" inbox --hook codex`

func codexHooks() []codexHook {
	out := make([]codexHook, 0, len(codexInboxHookEvents))
	for _, ev := range codexInboxHookEvents {
		out = append(out, codexHook{Event: ev, Command: codexHookCommand, Timeout: 5})
	}
	return out
}

func snakeEvent(ev string) string {
	var b strings.Builder
	for i, r := range ev {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

func codexTrustKey(h codexHook) string {
	return "/<session-flags>/config.toml:" + snakeEvent(h.Event) + ":0:0"
}

func codexTrustHash(h codexHook) string {
	type handler struct {
		Async   bool   `json:"async"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
		Type    string `json:"type"`
	}
	type identity struct {
		EventName string    `json:"event_name"`
		Hooks     []handler `json:"hooks"`
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(identity{EventName: snakeEvent(h.Event), Hooks: []handler{{Command: h.Command, Timeout: h.Timeout, Type: "command"}}})
	sum := sha256.Sum256(bytes.TrimRight(buf.Bytes(), "\n"))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func codexTrusted() map[string]string {
	h := firstNonEmpty(os.Getenv("CODEX_HOME"), filepath.Join(os.Getenv("HOME"), ".codex"))
	f, err := os.Open(filepath.Join(h, "config.toml"))
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[string]string{}
	section := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "[") {
			section = ""
			if k, ok := strings.CutPrefix(l, `[hooks.state."`); ok {
				if k, ok = strings.CutSuffix(k, `"]`); ok {
					section = k
				}
			}
			continue
		}
		if section == "" {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if ok && strings.TrimSpace(k) == "trusted_hash" {
			out[section] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}

type hookAuth struct {
	Authorized bool   `json:"authorized"`
	Detail     string `json:"detail"`
}

func codexHookAuth() hookAuth {
	trusted := codexTrusted()
	var missing []string
	for _, h := range codexHooks() {
		if trusted[codexTrustKey(h)] != codexTrustHash(h) {
			missing = append(missing, h.Event)
		}
	}
	if len(missing) == 0 {
		return hookAuth{Authorized: true, Detail: "Codex trusts ShadowSync's hooks"}
	}
	return hookAuth{Detail: "Codex hasn't approved ShadowSync's hooks (" + strings.Join(missing, ", ") + "): start ss codex and choose Trust all and continue"}
}

func claudeConfigFile() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, ".claude.json")
	}
	return filepath.Join(os.Getenv("HOME"), ".claude.json")
}

func claudeHookAuth(root string) hookAuth {
	var cfg struct {
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	b, err := os.ReadFile(claudeConfigFile())
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	}
	no := hookAuth{Detail: "Claude Code hasn't been allowed to trust this folder yet: start ss claude and accept the trust prompt"}
	if err != nil {
		return no
	}
	home := filepath.Clean(os.Getenv("HOME"))
	var starts []string
	starts = append(starts, filepath.Clean(root))
	if r, err := filepath.EvalSymlinks(root); err == nil && r != starts[0] {
		starts = append(starts, r)
	}
	for _, d := range starts {
		for {
			if d != home && cfg.Projects[d].Trusted {
				return hookAuth{Authorized: true, Detail: "Claude Code trusts " + d}
			}
			if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
				break
			}
			p := filepath.Dir(d)
			if p == d {
				break
			}
			d = p
		}
	}
	return no
}

func hooksNote(agent, root string, args []string) string {
	switch agent {
	case "codex":
		if codexHookAuth().Authorized {
			return ""
		}
		if slices.Contains(args, "exec") {
			return "ss: Codex hasn't approved ShadowSync's hooks yet, so this run gets no team broadcasts. Start ss codex once and choose \"Trust all and continue\"."
		}
		return "ss: Codex will ask you to review ShadowSync's hooks: choose \"Trust all and continue\" so it gets team broadcasts."
	case "claude":
		if slices.Contains(args, "-p") || slices.Contains(args, "--print") || claudeHookAuth(root).Authorized {
			return ""
		}
		return "ss: Claude Code will ask whether you trust this folder: accept it so ShadowSync's hooks run and it gets team broadcasts."
	}
	return ""
}

func cmdHooks(_ context.Context, args []string) error {
	switch {
	case len(args) == 0:
		return usageError("hooks", "missing subcommand: status")
	case args[0] != "status":
		return usageError("hooks", "unknown subcommand "+strconvQuote(args[0]))
	}
	fs := newFlags("hooks status")
	agent := fs.String("agent", "", "")
	asJSON := fs.Bool("json", false, "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("hooks", fs.Args())
	}
	if *agent != "" && *agent != "claude" && *agent != "codex" {
		return usageError("hooks", "--agent must be claude or codex")
	}
	out := map[string]hookAuth{}
	if *agent == "" || *agent == "codex" {
		out["codex"] = codexHookAuth()
	}
	if *agent == "" || *agent == "claude" {
		v, err := vaultFromFlag(*vaultFlag)
		if err != nil {
			return err
		}
		out["claude"] = claudeHookAuth(v.Root)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetEscapeHTML(false)
		return enc.Encode(out)
	}
	for _, a := range []string{"claude", "codex"} {
		if s, ok := out[a]; ok {
			mark := green("✓")
			if !s.Authorized {
				mark = accent("!")
			}
			fmt.Printf("%s %s: %s\n", mark, a, s.Detail)
		}
	}
	return nil
}
