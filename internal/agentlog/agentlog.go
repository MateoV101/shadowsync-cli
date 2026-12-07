package agentlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

const hourLayout = "2006-01-02T15"

const (
	MaxCmd       = 4 << 10
	MaxInlineOut = 512
	MaxOutFile   = 1 << 20
	TSFormat     = "20060102T150405Z"
)

type Record struct {
	TS       time.Time `json:"ts"`
	Operator string    `json:"operator"`
	Device   string    `json:"device,omitempty"`
	Agent    string    `json:"agent"`
	Tool     string    `json:"tool"`
	Targets  []string  `json:"targets,omitempty"`
	Cmd      string    `json:"cmd"`
	CWD      string    `json:"cwd,omitempty"`
	Exit     *int      `json:"exit,omitempty"`
	Ms       int64     `json:"ms,omitempty"`
	Out      string    `json:"out,omitempty"`
	OutFile  string    `json:"out_file,omitempty"`
	Trunc    bool      `json:"truncated,omitempty"`
}

func RawDir(op string) string { return "operators/" + op + "/collected/raw" }

func LogDir(op string) string { return RawDir(op) + "/log" }

func Append(root string, rec Record, output []byte) (Record, error) {
	if !pathnorm.ValidOperator(rec.Operator) {
		return rec, fmt.Errorf("invalid operator name %q", rec.Operator)
	}
	if rec.TS.IsZero() {
		rec.TS = time.Now()
	}
	rec.TS = rec.TS.UTC()
	rec.Cmd = Redact(rec.Cmd)
	output = []byte(Redact(string(output)))
	if len(rec.Cmd) > MaxCmd {
		rec.Cmd = truncUTF8(rec.Cmd, MaxCmd) + "…"
	}
	rec.Device = Slug(truncUTF8(rec.Device, min(len(rec.Device), 8)))
	if rec.Device == "x" {
		rec.Device = ""
	}
	if rec.Tool == "" {
		rec.Tool, rec.Targets = Analyze(rec.Cmd)
	}
	base := filepath.Join(root, filepath.FromSlash(RawDir(rec.Operator)))
	switch out := strings.TrimRight(string(output), "\n"); {
	case out == "":
	case len(out) <= MaxInlineOut && utf8.ValidString(out):
		rec.Out = out
	default:
		slug := "out"
		if len(rec.Targets) > 0 {
			slug = Slug(rec.Targets[0])
		}
		name := rec.TS.Format(TSFormat) + "-" + slug + ".out"
		dir := filepath.Join(base, Slug(rec.Tool))
		data := []byte(out)
		if len(data) > MaxOutFile {
			data, rec.Trunc = append(data[:MaxOutFile:MaxOutFile], "\n[truncated by ss]\n"...), true
		}
		if err := os.MkdirAll(dir, 0o755); err == nil {
			p := uniqueName(filepath.Join(dir, name))
			if os.WriteFile(p, data, 0o644) == nil {
				rel, _ := filepath.Rel(root, p)
				rec.OutFile = filepath.ToSlash(rel)
			}
		}
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return rec, err
	}
	dir := filepath.Join(root, filepath.FromSlash(LogDir(rec.Operator)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return rec, err
	}
	name := rec.TS.Format(hourLayout)
	if rec.Device != "" {
		name += "--" + rec.Device
	}
	f, err := os.OpenFile(filepath.Join(dir, name+".jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return rec, err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return rec, err
}

func uniqueName(p string) string {
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	for i := 2; ; i++ {
		c := strings.TrimSuffix(p, ext) + fmt.Sprintf("-%d", i) + ext
		if _, err := os.Lstat(c); err != nil {
			return c
		}
	}
}

func truncUTF8(s string, n int) string {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

var wrappers = map[string]bool{
	"sudo": true, "doas": true, "env": true, "timeout": true, "nice": true, "nohup": true, "time": true,
	"stdbuf": true, "proxychains": true, "proxychains4": true, "unbuffer": true, "command": true, "exec": true,
	"caffeinate": true, "xargs": true,
}

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

var excludeFlags = map[string]bool{"--exclude": true, "--excludefile": true, "--exclude-hosts": true, "-eh": true}

var Noise = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "grep": true, "rg": true, "sed": true, "awk": true,
	"find": true, "echo": true, "printf": true, "pwd": true, "cd": true, "which": true, "wc": true, "sort": true,
	"uniq": true, "cut": true, "tr": true, "mkdir": true, "touch": true, "cp": true, "mv": true, "rm": true,
	"chmod": true, "test": true, "[": true, "true": true, "false": true, "date": true, "jq": true, "less": true,
	"file": true, "stat": true, "tee": true, "diff": true, "git": true, "ss": true, "export": true, "source": true,
	"sleep": true, "clear": true, "history": true, "man": true, "type": true, "basename": true, "dirname": true,
	"xxd": true, "column": true, "realpath": true, "readlink": true, "env": true, "set": true, "unset": true,
}

func Analyze(cmd string) (tool string, targets []string) {
	words := splitWords(cmd)
	tool = pickTool(words, 0)
	seen := map[string]bool{}
	var walk func(words []string, depth int)
	walk = func(words []string, depth int) {
		for i, w := range words {
			if len(targets) >= 16 {
				return
			}
			if i > 0 && (words[i-1] == "-m" || excludeFlags[words[i-1]]) {
				continue
			}
			if strings.HasPrefix(w, "--exclude=") {
				continue
			}
			if strings.ContainsAny(w, " \t\n") && depth < 3 {
				walk(splitWords(w), depth+1)
				continue
			}
			for _, t := range targetsIn(w) {
				if !seen[t] {
					seen[t] = true
					targets = append(targets, t)
				}
			}
		}
	}
	walk(words, 0)
	return tool, targets
}

func Trivial(cmd string) bool {
	tool, targets := Analyze(cmd)
	return Noise[tool] && len(targets) == 0
}

func pickTool(words []string, depth int) string {
	first := ""
	start := 0
	for i := 0; i <= len(words); i++ {
		if i < len(words) && !isSep(words[i]) {
			continue
		}
		if i > start {
			t := toolOf(words[start:i], depth)
			if first == "" {
				first = t
			}
			if !Noise[t] && t != "shell" {
				return t
			}
		}
		start = i + 1
	}
	if first == "" {
		return "shell"
	}
	return first
}

func isSep(w string) bool { return w == ";" || w == "|" || w == "&" || w == "(" || w == ")" }

func toolOf(words []string, depth int) string {
	for i := 0; i < len(words); i++ {
		w := words[i]
		switch {
		case w == "" || w == "{" || w == "!" || isAssign(w):
			continue
		case w == ">" || w == "<":
			i++
			continue
		case strings.HasPrefix(w, "-"):
			continue
		}
		b := path.Base(w)
		if wrappers[b] {

			for i+1 < len(words) && (strings.HasPrefix(words[i+1], "-") || isNumberish(words[i+1])) {
				i++
				if (b == "nice" || b == "timeout" || b == "sudo") && i+1 < len(words) && isNumberish(words[i+1]) {
					i++
				}
			}
			continue
		}
		if shells[b] && depth < 3 {
			for j := i + 1; j < len(words); j++ {
				if isCFlag(words[j]) && j+1 < len(words) {
					return pickTool(splitWords(words[j+1]), depth+1)
				}
			}
		}
		if b == "python" || b == "python3" || b == "ruby" || b == "perl" || b == "node" {

			for j := i + 1; j < len(words); j++ {
				if words[j] == "-m" && j+1 < len(words) {
					return Slug(words[j+1])
				}
				if !strings.HasPrefix(words[j], "-") {
					return Slug(strings.TrimSuffix(path.Base(words[j]), path.Ext(words[j])))
				}
			}
		}
		return Slug(b)
	}
	return "shell"
}

func isCFlag(w string) bool {
	return len(w) >= 2 && w[0] == '-' && w[1] != '-' && strings.HasSuffix(w, "c")
}

func isAssign(w string) bool {
	k, _, ok := strings.Cut(w, "=")
	if !ok || k == "" {
		return false
	}
	for i, r := range k {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func isNumberish(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r == '.' || r == 's' || r == 'm' || r == 'h') {
			return false
		}
	}
	return s[0] >= '0' && s[0] <= '9'
}

func splitWords(s string) []string {
	var out []string
	var cur strings.Builder
	inWord := false
	quote := rune(0)
	flush := func() {
		if inWord {
			out = append(out, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			switch {
			case r == quote:
				quote = 0
			case r == '\\' && quote == '"' && i+1 < len(rs):
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			inWord = true
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		case r == ';' || r == '|' || r == '&' || r == '>' || r == '<' || r == '(' || r == ')':
			flush()
			out = append(out, string(r))
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	flush()
	return out
}

var (
	reIP     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?:/\d{1,2}|-\d{1,3})?\b`)
	reDomain = regexp.MustCompile(`^(?:\*\.)?(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,24}$`)
	fileExt  = map[string]bool{
		"xml": true, "txt": true, "json": true, "jsonl": true, "md": true, "py": true, "sh": true, "go": true,
		"out": true, "log": true, "csv": true, "html": true, "js": true, "gnmap": true, "nmap": true, "pcap": true,
		"conf": true, "yaml": true, "yml": true, "toml": true, "ini": true, "zip": true, "gz": true, "tar": true,
		"lst": true, "list": true, "rb": true, "pl": true, "exe": true, "dll": true, "ps1": true, "bin": true,
		"pem": true, "key": true, "crt": true, "req": true, "db": true, "sqlite": true, "kirbi": true, "ccache": true,
	}
)

func targetsIn(w string) []string {
	var out []string
	if strings.Contains(w, "://") {
		if u, err := url.Parse(w); err == nil && u.Hostname() != "" {
			h := strings.ToLower(u.Hostname())
			if ip := net.ParseIP(h); h == "localhost" || ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
				return nil
			}
			return []string{h}
		}
	}
	for _, m := range reIP.FindAllString(w, -1) {
		ipPart, _, _ := strings.Cut(strings.SplitN(m, "-", 2)[0], "/")
		if ip := net.ParseIP(ipPart); ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
			out = append(out, m)
		}
	}
	if len(out) > 0 {
		return out
	}

	h := w
	if _, after, ok := strings.Cut(h, "@"); ok {
		h = after
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if reDomain.MatchString(h) && !strings.Contains(h, "/") {
		tld := h[strings.LastIndex(h, ".")+1:]
		if !fileExt[tld] && h != "localhost" {
			out = append(out, h)
		}
	}
	return out
}

var reSlug = regexp.MustCompile(`[^a-z0-9._-]+`)

func Slug(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "/", "-")
	s = strings.ReplaceAll(s, ":", "-")
	s = reSlug.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-.")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-.")
	}
	if s == "" {
		return "x"
	}
	return s
}

func ReadRecent(root, op string, since time.Time) ([]Record, error) {
	dir := filepath.Join(root, filepath.FromSlash(LogDir(op)))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	floor := since.UTC().Truncate(time.Hour).Add(-time.Hour)
	ceil := time.Now().UTC().Add(2 * time.Hour)
	var names []string
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".jsonl") {
			continue
		}
		stamp, ok := fileStamp(n)
		if !ok || stamp.Before(floor) || stamp.After(ceil.Add(24*time.Hour)) {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > MaxLogFiles {
		names = names[len(names)-MaxLogFiles:]
	}
	var out []Record
	seen := map[string]bool{}
	for _, n := range names {
		b, err := readTail(filepath.Join(dir, n), MaxLogRead)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			var r Record
			if line == "" || seen[line] || json.Unmarshal([]byte(line), &r) != nil {
				continue
			}
			seen[line] = true
			if r.TS.After(since) && !r.TS.After(ceil) && len(out) < MaxLogRecords {
				out = append(out, r)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS.Before(out[j].TS) })
	return out, nil
}

const (
	MaxLogFiles   = 48
	MaxLogRead    = 4 << 20
	MaxLogRecords = 20000
)

func readTail(p string, n int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := max(fi.Size()-n, 0)
	b := make([]byte, fi.Size()-off)
	_, err = f.ReadAt(b, off)
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b, err
}

func fileStamp(name string) (time.Time, bool) {
	if len(name) >= 13 {
		if t, err := time.Parse(hourLayout, name[:13]); err == nil {
			return t, true
		}
	}
	if len(name) >= 10 {
		if t, err := time.Parse("2006-01-02", name[:10]); err == nil {
			return t.Add(23 * time.Hour), true
		}
	}
	return time.Time{}, false
}

var (
	reSSKey = regexp.MustCompile(`ssk_[0-9a-fA-F]{8,}_[A-Za-z0-9]+(?:\.[0-9a-fA-F]+)?`)

	reSSCode  = regexp.MustCompile(`ssc_[0-9a-f]{16}_[a-z0-9]+(?:\.[0-9a-f]+)?`)
	rePrivKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\z)`)
)

var (
	reTokens     = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,}|glpat-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|sk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}|AIza[0-9A-Za-z_-]{35}|eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
	reAuthHeader = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*:\s*(?:bearer|basic|token|digest|negotiate|ntlm)\s+)[^\s'"]+`)
	reKeyHeader  = regexp.MustCompile(`(?i)\b((?:x-api-key|api-key|x-auth-token|private-token|cookie)\s*:\s*)[^\r\n'"]+`)
	reSecretFlag = regexp.MustCompile(`(?i)(\s--?(?:password|passwd|pass|token|api-?key|secret|client-secret)(?:=|\s+))('[^']*'|"[^"]*"|[^\s'"]+)`)
	reSecretVar  = regexp.MustCompile(`(?i)\b(?:([A-Za-z0-9_]*(?:token|secret|passw(?:or)?d|passwd|api_?key|access_?key|private_?key|credentials?|_pwd)[A-Za-z0-9_]*|[A-Za-z0-9_]+auth[A-Za-z0-9_]*)([ \t]*=[ \t]*)('[^'\n]*'|"[^"\n]*"|[^\s'"=][^\s'"]*)|([A-Za-z_][A-Za-z0-9_]*(?:token|secret|passw(?:or)?d|passwd|api_?key|access_?key|private_?key|credentials?|auth|_pwd)[A-Za-z0-9_]*|password|secret|token|api_?key)([ \t]*:[ \t]+)('[^'\n]*'|"[^"\n]*"|[^\s'"]+))`)
	reSecretJSON = regexp.MustCompile(`(?i)("[A-Za-z0-9_.-]*(?:token|secret|passw(?:or)?d|passwd|api_?key|access_?key|private_?key|credentials?|_pwd)[A-Za-z0-9_.-]*"[ \t]*:[ \t]*)"(?:[^"\\\n]|\\.)*"`)
	reNetrc      = regexp.MustCompile(`(?i)\b((?:machine\s+\S+|default\s+login\s+\S+)(?:\s+(?:login|account|port)\s+\S+)*\s+password\s+)\S+`)
	reAzureKey   = regexp.MustCompile(`(?i)\b((?:AccountKey|SharedAccessKey)=)[^;\s'"]+`)
	reCurlUser   = regexp.MustCompile(`(\bcurl(?:[ \t][^\n|;&]*?)?[ \t](?:-u|--user)(?:[ \t]+|=)?['"]?[^\s:'"]*:)([^\s'"]+)`)
	reMySQLPass  = regexp.MustCompile(`(\b(?:mysql|mysqldump|mysqladmin|mariadb|mariadb-dump)(?:[ \t][^\n|;&]*?)?[ \t]-p)('[^']*'|"[^"]*"|[^\s'"]+)`)
	reSSHPass    = regexp.MustCompile(`(\bsshpass(?:[ \t][^\n|;&]*?)?[ \t]-p[ \t]*)('[^']*'|"[^"]*"|[^\s'"]+)`)
	reSMBUser    = regexp.MustCompile(`(\bsmbclient(?:[ \t][^\n|;&]*?)?(?:[ \t]-U[ \t]*|[ \t]--user[= \t]+)['"]?[^\s%'"]*%)([^\s'"]+)`)
	rePuTTYKey   = regexp.MustCompile(`(Private-Lines:[ \t]*\d+[ \t]*\r?\n)(?:[A-Za-z0-9+/=]+[ \t]*(?:\r?\n|\z))+`)
	reURLCreds   = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^@\s]+)@`)
	rePortPath   = regexp.MustCompile(`^\d+(?:[/?#]|$)`)
	reSecretEnv  = regexp.MustCompile(`(?i)(token|secret|passw|api_?key|access_?key|private_?key|credential|auth|session|cookie)`)
)

func secretEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if ok && len(v) >= 8 && !strings.HasPrefix(v, "/") && !strings.HasSuffix(k, "_SOCK") && (k == "SS_OBSIDIAN_KEY" || k == "SS_DEVICE_CODE" || reSecretEnv.MatchString(k)) {
			out = append(out, k, v)
		}
	}
	return out
}

var secretWords = []string{"token", "secret", "passw", "api", "key", "credential", "auth", "_pwd"}

func replaceLines(s string, re *regexp.Regexp, to string, words []string) string {
	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		line, rest, nl := strings.Cut(s, "\n")
		lower := strings.ToLower(line)
		hit := false
		for _, w := range words {
			if strings.Contains(lower, w) {
				hit = true
				break
			}
		}
		if hit {
			line = re.ReplaceAllString(line, to)
		}
		b.WriteString(line)
		if nl {
			b.WriteByte('\n')
		}
		s = rest
	}
	return b.String()
}

func Redact(s string) string {
	s = reSSKey.ReplaceAllString(s, "ssk_[redacted]")
	s = reSSCode.ReplaceAllString(s, "ssc_[redacted]")
	s = rePrivKey.ReplaceAllString(s, "[private key redacted]")
	env := secretEnv()
	for i := 0; i+1 < len(env); i += 2 {
		s = strings.ReplaceAll(s, env[i+1], "["+env[i]+" redacted]")
	}
	s = reTokens.ReplaceAllString(s, "[token redacted]")
	s = reAuthHeader.ReplaceAllString(s, "${1}[redacted]")
	s = reKeyHeader.ReplaceAllString(s, "${1}[redacted]")
	s = reSecretFlag.ReplaceAllString(s, "${1}[redacted]")
	lower := strings.ToLower(s)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(lower, w) {
				return true
			}
		}
		return false
	}
	for _, r := range []struct {
		re    *regexp.Regexp
		to    string
		words []string
	}{
		{rePuTTYKey, "${1}[private key redacted]\n", []string{"private-lines:"}},
		{reSecretJSON, `${1}"[redacted]"`, []string{`"`}},
		{reNetrc, "${1}[redacted]", []string{"machine", "default"}},
		{reAzureKey, "${1}[redacted]", []string{"accountkey=", "sharedaccesskey="}},
		{reCurlUser, "${1}[redacted]", []string{"curl"}},
		{reMySQLPass, "${1}[redacted]", []string{"mysql", "mariadb"}},
		{reSSHPass, "${1}[redacted]", []string{"sshpass"}},
		{reSMBUser, "${1}[redacted]", []string{"smbclient"}},
	} {
		if has(r.words...) {
			s = r.re.ReplaceAllString(s, r.to)
		}
	}
	if has(secretWords...) {
		s = replaceLines(s, reSecretVar, "${1}${2}${4}${5}[redacted]", secretWords)
	}
	s = reURLCreds.ReplaceAllStringFunc(s, func(m string) string {
		sub := reURLCreds.FindStringSubmatch(m)
		if rePortPath.MatchString(sub[2]) {
			return m
		}
		return sub[1] + "[redacted]@"
	})
	return s
}
