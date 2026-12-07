package cli

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/obsidianplugin"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

const (
	maxDownload    = 200 << 20
	releasesURLEnv = "SS_RELEASES_URL"
)

var errNotLoggedIn = errors.New("not logged in: run ss login first, so ss can ask your server which version to install")

var releaseOwner = "MateoV101"

var assetHosts = []string{"objects.githubusercontent.com", "release-assets.githubusercontent.com"}

const maxChecksums = 1 << 20

func releasesOverride() *url.URL {
	o := os.Getenv(releasesURLEnv)
	if o == "" {
		return nil
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return nil
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return nil
		}
	default:
		return nil
	}
	return u
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func releaseHost(u *url.URL) bool {
	if o := releasesOverride(); o != nil && strings.EqualFold(u.Host, o.Host) && (u.Scheme == "https" || u.Scheme == o.Scheme) {
		return true
	}
	return u.Scheme == "https" && strings.EqualFold(u.Hostname(), "github.com") && u.Port() == ""
}

func hostAllowed(u *url.URL, redirect bool) error {
	if releaseHost(u) {
		return nil
	}
	if redirect && u.Scheme == "https" && u.Port() == "" && slices.Contains(assetHosts, strings.ToLower(u.Hostname())) {
		return nil
	}
	return fmt.Errorf("refusing to download from %s: ss only installs releases from GitHub", safeText(u.Host))
}

func releasePath(u *url.URL, repo, version, name string) error {
	bad := fmt.Errorf("refusing to download %s: it isn't a github.com/%s/%s release", safeText(u.Path), releaseOwner, repo)
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(u.EscapedPath(), "%") {
		return bad
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 6 || !strings.EqualFold(parts[0], releaseOwner) || parts[1] != repo || parts[2] != "releases" || parts[3] != "download" {
		return bad
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return bad
		}
	}
	if version == "" || strings.TrimPrefix(parts[4], "v") != strings.TrimPrefix(version, "v") {
		return fmt.Errorf("refusing to download %s: it isn't release %s", safeText(u.Path), safeText(version))
	}
	if name != "" && parts[5] != name {
		return bad
	}
	return nil
}

func releaseURL(raw, repo, version, name string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := hostAllowed(u, false); err != nil {
		return nil, err
	}
	if err := releasePath(u, repo, version, name); err != nil {
		return nil, err
	}
	return u, nil
}

func fetchRelease(ctx context.Context, u *url.URL, repo, version, name string, limit int64, w io.Writer) (int64, error) {
	hc := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("too many redirects")
		}
		if err := hostAllowed(r.URL, true); err != nil {
			return err
		}
		if releaseHost(r.URL) {
			return releasePath(r.URL, repo, version, name)
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", client.UserAgent)
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("downloading %s: %s", name, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, fmt.Errorf("%s is larger than %d MB", name, limit>>20)
	}
	return n, nil
}

func releaseChecksum(ctx context.Context, asset *url.URL, repo, version, name string) ([]byte, error) {
	cu := *asset
	cu.Path = path.Join(path.Dir(asset.Path), "checksums.txt")
	cu.RawPath = ""
	var buf bytes.Buffer
	if _, err := fetchRelease(ctx, &cu, repo, version, "checksums.txt", maxChecksums, &buf); err != nil {
		return nil, fmt.Errorf("can't read the release's checksums.txt: %w", err)
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			sum, err := hex.DecodeString(f[0])
			if err != nil || len(sum) != sha256.Size {
				break
			}
			return sum, nil
		}
	}
	return nil, fmt.Errorf("the release's checksums.txt has no valid entry for %s", name)
}

func expectedAsset(repo, version string) []string {
	v := strings.TrimPrefix(version, "v")
	if repo == "shadowsync-obsidian-plugin" {
		return []string{"shadowsync-plugin_" + v + ".zip"}
	}
	base := "ss_" + v + "_" + runtime.GOOS + "_" + runtime.GOARCH
	return []string{base + ".tar.gz", base + ".zip"}
}

func download(ctx context.Context, d *client.Download, repo, version string, w io.Writer) error {
	if version == "" || d.Name == "" {
		return errors.New("the server named no version or file to download")
	}
	if !slices.Contains(expectedAsset(repo, version), d.Name) {
		return fmt.Errorf("refusing to download %s: expected %s", safeText(d.Name), safeText(strings.Join(expectedAsset(repo, version), " or ")))
	}
	u, err := releaseURL(d.URL, repo, version, d.Name)
	if err != nil {
		return err
	}
	want, err := releaseChecksum(ctx, u, repo, version, d.Name)
	if err != nil {
		return err
	}
	if d.SHA256 != "" {
		if told, err := hex.DecodeString(d.SHA256); err != nil || !bytes.Equal(told, want) {
			return fmt.Errorf("the server's checksum for %s doesn't match the release's checksums.txt: not installing it", d.Name)
		}
	}
	var buf bytes.Buffer
	h := sha256.New()
	n, err := fetchRelease(ctx, u, repo, version, d.Name, maxDownload, io.MultiWriter(&buf, h))
	if err != nil {
		return err
	}
	if d.Size > 0 && n != d.Size {
		return fmt.Errorf("%s: got %d bytes, expected %d", d.Name, n, d.Size)
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return fmt.Errorf("%s doesn't match its checksum: not installing it", d.Name)
	}
	_, err = w.Write(buf.Bytes())
	return err
}

func extractFile(archive []byte, name, want string) ([]byte, error) {
	if strings.HasSuffix(name, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == want && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, maxDownload))
			}
		}
		return nil, fmt.Errorf("%s has no %s", name, want)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, fmt.Errorf("%s has no %s", name, want)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == want {
			return io.ReadAll(io.LimitReader(tr, maxDownload))
		}
	}
}

func unzipPlugin(archive []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		base := path.Base(f.Name)
		if f.FileInfo().IsDir() || !slices.Contains(obsidianplugin.Files, base) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 32<<20))
		rc.Close()
		if err != nil {
			return nil, err
		}
		out[base] = b
	}
	for _, f := range obsidianplugin.Files {
		if _, ok := out[f]; !ok {
			return nil, errors.New("the plugin release has no " + f)
		}
	}
	return out, nil
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "ss.exe"
	}
	return "ss"
}

func installTarget(force bool) (string, error) {
	if p := invokedPath(); devSymlink(p) && !force {
		return "", fmt.Errorf("%s is a symlink (a development install): rebuild it, or run ss update --force to replace %s", p, selfPath())
	}
	return selfPath(), nil
}

func invokedPath() string {
	a := os.Args[0]
	if !strings.ContainsRune(a, os.PathSeparator) {
		if p, err := exec.LookPath(a); err == nil {
			return p
		}
	}
	return a
}

func devSymlink(p string) bool {
	st, err := os.Lstat(p)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return false
	}
	t, err := os.Readlink(p)
	return err != nil || t != binaryName()
}

func cmdUpdate(ctx context.Context, args []string) error {
	fs := newFlags("update")
	check := fs.Bool("check", false, "")
	yes := fs.Bool("yes", false, "")
	fs.BoolVar(yes, "y", false, "")
	force := fs.Bool("force", false, "")
	finish := fs.Bool("finish", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("update", fs.Args())
	}
	if *finish {
		return finishUpdate(ctx)
	}
	v, serverURL, err := serverVersions(ctx)
	if err != nil {
		return err
	}
	cur := plainVersion()
	fmt.Printf("ss %s on %s; server %s %s\n", cur, platform(), safeText(v.Server.Version), dim("("+safeText(serverURL)+")"))
	if v.SS == nil {
		if v.CheckedAt == nil {
			return errors.New("the server hasn't checked for releases yet: ask your admin to click Check now on the console's Settings page")
		}
		return errors.New("the server has no ss release it accepts for this machine yet")
	}
	target := v.SS.Version
	if _, ok := parseSemver(target); !ok {
		return fmt.Errorf("the server recommends ss %q, which isn't a valid version: not installing it", safeText(target))
	}
	needSS := !sameVersion(cur, target) && (v.Client.UpdateAvailable || v.Client.Required || version == "dev")
	downgrade := needSS && versionLess(target, cur)
	if !needSS {
		okf("ss %s is what this server recommends", cur)
		if *check {
			return nil
		}
		return finishUpdate(ctx)
	}
	verb := "update"
	if downgrade {
		verb = "go back"
	}
	fmt.Printf("%s ss %s → %s %s\n", strings.ToUpper(verb[:1])+verb[1:], cur, target, dim("(recommended by your server)"))
	if v.SS.Download == nil {
		return fmt.Errorf("release %s has no download for %s", target, platform())
	}
	if *check {
		nextf("ss update")
		return nil
	}
	dst, err := installTarget(*force)
	if err != nil {
		return err
	}
	if downgrade && !interactive() {
		return fmt.Errorf("ss %s is older than this one: run ss update in a terminal to confirm going back", target)
	}
	if !*yes || downgrade {
		if !interactive() {
			return errors.New("run ss update --yes to install without asking")
		}
		msg := fmt.Sprintf("Install ss %s over %s? [y/N] ", target, dst)
		if downgrade {
			msg = fmt.Sprintf("Your server doesn't accept ss %s. Install %s instead? [y/N] ", cur, target)
		}
		ans, err := readLine(msg)
		if err != nil || !strings.HasPrefix(strings.ToLower(ans), "y") {
			return errors.New("not updated")
		}
	}
	var buf bytes.Buffer
	if err := download(ctx, v.SS.Download, "shadowsync-cli", target, &buf); err != nil {
		return err
	}
	bin, err := extractFile(buf.Bytes(), v.SS.Download.Name, binaryName())
	if err != nil {
		return err
	}
	if err := replaceBinary(ctx, dst, bin, target); err != nil {
		return err
	}
	okf("installed ss %s at %s", target, dst)
	cmd := exec.CommandContext(ctx, dst, "update", "--finish")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func replaceBinary(ctx context.Context, dst string, bin []byte, want string) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".ss-update-*")
	if err != nil {
		return fmt.Errorf("can't write next to %s (%w): reinstall with the one-line installer", dst, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_, werr := tmp.Write(bin)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		return errors.Join(werr, cerr)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil { //nolint:gosec // G302: the new ss must be executable
		return err
	}
	vctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, tmpName, "--version").Output()
	if got := strings.TrimSpace(string(out)); err != nil || !sameVersion(strings.TrimPrefix(got, "ss "), want) {
		return fmt.Errorf("the downloaded ss doesn't run or reports %q, not %s: not installing it", got, want)
	}
	if runtime.GOOS == "windows" {
		old := dst + ".old"
		_ = os.Remove(old)
		if err := os.Rename(dst, old); err != nil {
			return err
		}
		if err := os.Rename(tmpName, dst); err != nil {
			_ = os.Rename(old, dst)
			return err
		}
		return nil
	}
	return os.Rename(tmpName, dst)
}

func knownVaults() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if seen[p] {
			return
		}
		if st, err := os.Stat(filepath.Join(p, vaultsync.StateDir)); err != nil || !st.IsDir() {
			return
		}
		if !sameSSHome(pluginSSHome(p), os.Getenv("SS_HOME")) {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, p := range registeredVaults() {
		add(p)
	}
	if d, err := config.VaultsDir(); err == nil {
		if ents, err := os.ReadDir(d); err == nil {
			for _, e := range ents {
				if e.IsDir() {
					add(filepath.Join(d, e.Name()))
				}
			}
		}
	}
	add(vaultRootHere())
	slices.Sort(out)
	return out
}

func finishUpdate(ctx context.Context) error {
	vaults := knownVaults()
	var remote *client.Versions
	if v, _, err := serverVersions(ctx); err == nil {
		remote = v
	}
	var fromRelease map[string][]byte
	relVersion := ""
	if remote != nil && remote.Plugin != nil && remote.Plugin.Download != nil && versionLess(obsidianplugin.Version(), remote.Plugin.Version) {
		var buf bytes.Buffer
		if err := download(ctx, remote.Plugin.Download, "shadowsync-obsidian-plugin", remote.Plugin.Version, &buf); err != nil {
			warnf("plugin %s: %v; using the one bundled with ss", safeText(remote.Plugin.Version), err)
		} else if files, err := unzipPlugin(buf.Bytes()); err != nil {
			warnf("plugin %s: %v; using the one bundled with ss", safeText(remote.Plugin.Version), err)
		} else if mv := manifestVersion(files["manifest.json"]); !sameVersion(mv, remote.Plugin.Version) {
			warnf("plugin %s: the release's manifest says %q; using the one bundled with ss", safeText(remote.Plugin.Version), mv)
		} else {
			fromRelease, relVersion = files, remote.Plugin.Version
		}
	}
	updated := 0
	for _, root := range vaults {
		have := installedPluginVersion(root)
		if _, err := os.Stat(filepath.Join(pluginDir(root), "manifest.json")); err != nil {
			continue
		}
		var err error
		want := obsidianplugin.Version()
		if fromRelease != nil {
			want = relVersion
			err = obsidianplugin.InstallFiles(filepath.Dir(pluginDir(root)), fromRelease)
		} else {
			err = obsidianplugin.Install(filepath.Dir(pluginDir(root)))
		}
		now := installedPluginVersion(root)
		switch {
		case err != nil:
			warnf("%s: plugin not updated: %v", root, err)
		case sameVersion(have, now) && !sameVersion(now, want):
			fmt.Printf("%s %s: plugin %s is newer than %s; left as it is\n", dim("·"), root, have, want)
		case sameVersion(have, now):
			fmt.Printf("%s %s: plugin %s\n", dim("·"), root, now)
		default:
			okf("%s: plugin %s → %s", root, orDash(have), now)
			updated++
		}
	}
	restartSyncDaemons(ctx, vaults)
	if updated > 0 {
		fmt.Println(dim("Reload Obsidian (or turn the ShadowSync plugin off and on) to use the new plugin."))
	}
	return nil
}

func restartSyncDaemons(ctx context.Context, vaults []string) {
	self := selfPath()
	for _, root := range vaults {
		b, err := os.ReadFile(filepath.Join(root, vaultsync.StateDir, "sync.pid"))
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || pid <= 1 || pid == os.Getpid() {
			continue
		}
		if _, name, ok := procInfo(pid); !ok || strings.TrimSuffix(name, ".exe") != "ss" {
			continue
		}
		if err := stopProcess(pid); err != nil {
			continue
		}
		for i := 0; i < 20 && pidAlive(pid); i++ {
			time.Sleep(150 * time.Millisecond)
		}
		cmd := exec.CommandContext(context.WithoutCancel(ctx), self, "sync", "--start")
		cmd.Dir = root
		cmd.Env = os.Environ()
		if h := pluginSSHome(root); h != "" {
			cmd.Env = append(cmd.Env, "SS_HOME="+h)
		}
		if err := cmd.Run(); err != nil {
			warnf("%s: background sync didn't restart (%v); it starts again when you open the vault", root, err)
			continue
		}
		okf("%s: background sync restarted on ss %s", root, plainVersion())
	}
}

func sameSSHome(a, b string) bool {
	norm := func(p string) string {
		if p == "" {
			return ""
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	return norm(a) == norm(b)
}

func pluginSSHome(root string) string {
	b, err := os.ReadFile(filepath.Join(pluginDir(root), "data.json"))
	if err != nil {
		return ""
	}
	var d struct {
		SSHome string `json:"ssHome"`
	}
	_ = json.Unmarshal(b, &d)
	return d.SSHome
}

func manifestVersion(b []byte) string {
	var m struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(b, &m)
	return m.Version
}
