package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/obsidianplugin"
	"github.com/MateoV101/shadowsync-cli/internal/textsafe"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

var version = "dev"

func resolveVersion(build string) string {
	if build != "" && build != "dev" {
		return build
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

func versionLabel() string {
	if version == "dev" {
		return "development build"
	}
	return "v" + strings.TrimPrefix(version, "v")
}

func plainVersion() string { return strings.TrimPrefix(version, "v") }

func platform() string { return runtime.GOOS + "/" + runtime.GOARCH }

func setClientIdentity() {
	client.UserAgent = "ss/" + plainVersion() + " (" + platform() + ")"
	client.PluginVersion = pluginVersionHere
}

type semver struct {
	n   [3]int
	pre []string
}

func numericID(id string) bool {
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return id != ""
}

func validPrerelease(pre string) ([]string, bool) {
	ids := strings.Split(pre, ".")
	for _, id := range ids {
		if id == "" || (numericID(id) && len(id) > 1 && id[0] == '0') {
			return nil, false
		}
		for _, c := range id {
			if !(c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				return nil, false
			}
		}
	}
	return ids, true
}

func cmpIdent(a, b string) int {
	an, bn := numericID(a), numericID(b)
	switch {
	case an && bn:
		if len(a) != len(b) {
			return cmpInt(len(a), len(b))
		}
		return strings.Compare(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func safeText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || textsafe.Hidden(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

func parseSemver(s string) (semver, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, dash := strings.Cut(s, "-")
	if dash && pre == "" {
		return semver{}, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var v semver
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 || (len(p) > 1 && p[0] == '0') {
			return semver{}, false
		}
		v.n[i] = x
	}
	if pre != "" {
		ids, ok := validPrerelease(pre)
		if !ok {
			return semver{}, false
		}
		v.pre = ids
	}
	return v, true
}

func cmpSemver(a, b semver) int {
	for i := range 3 {
		if a.n[i] != b.n[i] {
			if a.n[i] < b.n[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		if c := cmpIdent(a.pre[i], b.pre[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(a.pre), len(b.pre))
}

func versionLess(a, b string) bool {
	x, ok1 := parseSemver(a)
	y, ok2 := parseSemver(b)
	return ok1 && ok2 && cmpSemver(x, y) < 0
}

func sameVersion(a, b string) bool {
	x, ok1 := parseSemver(a)
	y, ok2 := parseSemver(b)
	return ok1 && ok2 && cmpSemver(x, y) == 0
}

func vaultRootHere() string {
	start := os.Getenv("SS_VAULT")
	if start == "" {
		start, _ = os.Getwd()
	}
	if start == "" {
		return ""
	}
	d, err := filepath.Abs(start)
	if err != nil {
		return ""
	}
	for {
		if st, err := os.Stat(filepath.Join(d, vaultsync.StateDir)); err == nil && st.IsDir() {
			return d
		}
		p := filepath.Dir(d)
		if p == d {
			return ""
		}
		d = p
	}
}

func pluginDir(root string) string {
	return filepath.Join(root, ".obsidian", "plugins", obsidianplugin.ID)
}

func installedPluginVersion(root string) string {
	if root == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(pluginDir(root), "manifest.json"))
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if _, ok := parseSemver(m.Version); !ok {
		return ""
	}
	return m.Version
}

var pluginHere struct {
	sync.Mutex
	at time.Time
	v  string
}

func pluginVersionHere() string {
	pluginHere.Lock()
	defer pluginHere.Unlock()
	if pluginHere.at.IsZero() || time.Since(pluginHere.at) > time.Minute {
		pluginHere.v, pluginHere.at = installedPluginVersion(vaultRootHere()), time.Now()
	}
	return pluginHere.v
}

type versionReport struct {
	SS              string           `json:"ss"`
	Platform        string           `json:"platform"`
	Path            string           `json:"path"`
	PluginBundled   string           `json:"plugin_bundled"`
	PluginInstalled string           `json:"plugin_installed,omitempty"`
	Vault           string           `json:"vault,omitempty"`
	Server          *client.Versions `json:"server,omitempty"`
	ServerURL       string           `json:"server_url,omitempty"`
	ServerError     string           `json:"server_error,omitempty"`
	Advice          string           `json:"advice,omitempty"`
}

func serverVersions(ctx context.Context) (*client.Versions, string, error) {
	if _, _, err := config.LoadProfile(); err != nil {
		return nil, "", errNotLoggedIn
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, p, err := connect(cctx)
	if err != nil {
		return nil, "", err
	}
	v, err := c.ReleaseVersions(cctx, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, p.APIURL, err
	}
	return &v, p.APIURL, nil
}

func cmdVersion(ctx context.Context, args []string) error {
	fs := newFlags("version")
	asJSON := fs.Bool("json", false, "")
	offline := fs.Bool("offline", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("version", fs.Args())
	}
	root := vaultRootHere()
	rep := versionReport{SS: plainVersion(), Platform: platform(), Path: selfPath(), PluginBundled: obsidianplugin.Version(),
		PluginInstalled: installedPluginVersion(root), Vault: root}
	if !*offline {
		v, url, err := serverVersions(ctx)
		rep.Server, rep.ServerURL = v, url
		if err != nil && !errors.Is(err, errNotLoggedIn) {
			rep.ServerError = firstLine(err.Error(), "unreachable")
		}
	}
	rep.Advice = versionAdvice(rep)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(rep)
	}
	printVersionReport(os.Stdout, rep)
	return nil
}

func printVersionReport(w io.Writer, rep versionReport) {
	fmt.Fprintf(w, "ss %s %s\n", safeText(rep.SS), dim("("+rep.Platform+", "+rep.Path+")"))
	plugin := "Obsidian plugin " + rep.PluginBundled + " bundled"
	if rep.PluginInstalled != "" {
		plugin += ", " + rep.PluginInstalled + " installed in this vault"
	}
	fmt.Fprintln(w, plugin)
	switch {
	case rep.Server != nil:
		s := rep.Server
		line := "server " + safeText(s.Server.Version) + " " + dim("("+safeText(rep.ServerURL)+")")
		if s.Server.UpdateAvailable {
			line += dim(", " + safeText(s.Server.Latest) + " is out: tell your admin")
		}
		fmt.Fprintln(w, line)
		rec := "recommended for this server: ss " + orDash(safeText(pickVersion(s.SS))) + ", plugin " + orDash(safeText(pickVersion(s.Plugin)))
		if s.CheckedAt == nil {
			rec += dim(" (the server hasn't checked for releases yet)")
		}
		fmt.Fprintln(w, rec)
	case rep.ServerError != "":
		fmt.Fprintln(w, "server: "+dim("couldn't ask it ("+safeText(rep.ServerError)+")"))
	}
	if rep.Advice != "" {
		fmt.Fprintln(w, accent(safeText(rep.Advice)))
	}
}

func pickVersion(p *client.Pick) string {
	if p == nil {
		return ""
	}
	return p.Version
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func refusalNote(cur, server, minSS, recommended string) string {
	tooNew := minSS == "" || !versionLess(cur, minSS)
	switch {
	case tooNew && recommended != "":
		return "ss " + cur + " needs a newer server than this one (" + server + "). Run ss update to install " + recommended + ", which it accepts, or ask your admin to upgrade the server."
	case tooNew:
		return "ss " + cur + " needs a newer server than this one (" + server + "); ask your admin to upgrade the server."
	case recommended != "":
		return "This server needs ss " + minSS + " or newer: run ss update to install " + recommended + "."
	}
	return "This server needs ss " + minSS + " or newer; ask your admin."
}

func versionAdvice(rep versionReport) string {
	s := rep.Server
	if s == nil {
		return ""
	}
	switch {
	case s.Client.Required:
		return refusalNote(rep.SS, s.Server.Version, s.MinSS, pickVersion(s.SS))
	case s.Client.UpdateAvailable && s.SS != nil:
		return "ss " + s.SS.Version + " is available: run ss update."
	case s.Plugin != nil && rep.PluginInstalled != "" && versionLess(rep.PluginInstalled, s.Plugin.Version):
		return "Obsidian plugin " + s.Plugin.Version + " is available: run ss update."
	}
	return ""
}
