package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/inbox"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func syncStart(ctx context.Context, watch bool, vaultFlag string) error {
	if watch {
		return usageError("sync", "--start and --watch don't go together")
	}
	dir, _ := os.Getwd()
	if vaultFlag != "" {
		var err error
		if dir, err = filepath.Abs(config.ExpandHome(vaultFlag)); err != nil {
			return err
		}
	}
	v, err := loadVault(dir)
	if err != nil {
		return err
	}
	if vault.SyncRunning(v.Root) {
		fmt.Println("background sync is already running")
		return nil
	}
	return ensureSyncDaemon(ctx, v)
}

func waitNextCycle(ctx context.Context, backoff, interval time.Duration, kick, wake <-chan struct{}) (time.Duration, bool) {
	select {
	case <-ctx.Done():
		return backoff, true
	case <-time.After(backoff):
	case <-kick:
		backoff = interval
	case <-wake:
		select {
		case <-ctx.Done():
			return backoff, true
		case <-time.After(200 * time.Millisecond):
		}
		select {
		case <-wake:
		default:
		}
	}
	return backoff, false
}

func kickNow(root string) error {
	if err := kickSync(root); err != nil {
		return err
	}
	fmt.Println("asked background sync to sync now")
	return nil
}

type syncOpts struct {
	watch, now       bool
	allowDeletes     bool
	interval, settle time.Duration
	vault            string
}

func cmdSync(ctx context.Context, args []string) error {
	fs := newFlags("sync")
	var o syncOpts
	fs.BoolVar(&o.watch, "watch", false, "")
	start := fs.Bool("start", false, "")
	fs.BoolVar(&o.now, "now", false, "")
	fs.BoolVar(&o.allowDeletes, "allow-deletes", false, "")
	fs.DurationVar(&o.interval, "interval", 3*time.Second, "")
	fs.DurationVar(&o.settle, "settle", 3*time.Second, "")
	fs.StringVar(&o.vault, "vault", "", "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("sync", fs.Args())
	}
	if *start {
		if o.allowDeletes {
			return usageError("sync", "--start and --allow-deletes don't go together")
		}
		return syncStart(ctx, o.watch, o.vault)
	}
	if o.allowDeletes {
		if o.watch {
			return usageError("sync", "--watch and --allow-deletes don't go together")
		}
		root, _, err := findVaultAt(o.vault)
		if err != nil {
			return err
		}
		h, err := vaultsync.ApproveHeldDeletes(root)
		if err != nil {
			return err
		}
		if h.ID == "" {
			logf("sync: no deletions are on hold")
		} else {
			logf("sync: letting through the %d held deletion(s)", h.Deletes)
		}
		o.now = true
	}
	return runSync(ctx, o)
}

func runSync(ctx context.Context, o syncOpts) (retErr error) {
	watch, syncNow, interval, settle := &o.watch, &o.now, &o.interval, &o.settle
	root, vc, err := findVaultAt(o.vault)
	if err != nil {
		return err
	}
	if *syncNow && !*watch && vault.SyncRunning(root) {
		return kickNow(root)
	}

	lock, ok, err := filelock.TryLock(vault.LockPath(root))
	if err != nil {
		return err
	}
	if !ok {
		if *watch {
			return errors.New("another `ss sync` is already running for this vault")
		}
		fmt.Println("background sync is running for this vault; nothing to do")
		return nil
	}
	defer lock.Close()

	var sw *statusWriter
	if *watch {
		_ = os.WriteFile(filepath.Join(root, vaultsync.StateDir, "sync.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
		sw = newStatusWriter(root)
		defer func() { sw.Close(retErr) }()
	}
	c, p, err := connect(ctx)
	if err != nil {
		return err
	}
	s, err := vaultsync.Open(root, vc.Engagement, p.Operator, c, p.Device)
	if err != nil {
		return err
	}
	defer s.Close()
	s.Log = logf
	s.Secrets = deviceKeyNeedles
	if sw != nil {
		s.Progress = sw.progress
	}
	if *watch {

		s.Settle, s.MaxWait = *settle, 2*time.Minute
	}

	var live atomic.Pointer[client.Client]
	live.Store(c)
	wake := make(chan struct{}, 1)
	kick := make(chan struct{}, 1)
	if *watch {

		fetch, announced := make(chan struct{}, 1), make(chan struct{}, 1)
		go liveUpdates(ctx, &live, vc.Engagement, wake, fetch, announced, sw.live)
		go watchKick(ctx, root, kick, fetch)
		sw.inboxLatest(inbox.Latest(root))
		f := &inboxFetcher{root: root, eng: vc.Engagement, list: func() broadcastLister { return live.Load() }, onLatest: sw.inboxLatest,
			onNew: func(ctx context.Context) { queueCodexWakes(ctx, root, vc.Operator, logf) }}
		go f.run(ctx, fetch, announced)
	}
	backoff := *interval
	relogins := 0
	waiting := 0

	lastCheck := time.Now().Round(0)
	lastIter := lastCheck
	for {
		rep, err := s.Cycle(ctx)
		if err == nil {
			relogins = 0
			vault.SaveRole(root, s.Role())
		}
		switch {
		case err == nil && !*watch:
			syncedOnce(ctx, root, vc.Engagement, c, rep)
			return nil
		case err == nil:
			if rep.Changed() {
				logf("sync: %s", rep)
			}
			if rep.Waiting > 0 && rep.Waiting != waiting {
				logf("sync: waiting for %d file(s) to settle", rep.Waiting)
			}
			waiting = rep.Waiting
			backoff = *interval
			sw.idle(rep)
			sw.held(s.Held())
			sw.versions(s.Versions)
		case client.StatusOf(err) == http.StatusLocked:

			var ae *client.APIError
			msg := err.Error()
			if errors.As(err, &ae) {
				msg = ae.Message
			}
			return fmt.Errorf("%s. Sync stopped; your local copy is untouched", msg)
		case client.StatusOf(err) == http.StatusUnauthorized || isTLSAuthErr(err):

			if relogins++; relogins > 2 {
				return fmt.Errorf("still unauthorized after renewing the certificate: %w", err)
			}
			np, n, rerr := renewDevice(ctx, p, c.Credentials())
			if rerr != nil {
				if errors.Is(rerr, errNeedsRelink) || !*watch {
					return rerr
				}
				warnf("certificate renewal failed (retrying in %s): %v", backoff, rerr)
				sw.failed(stError, fmt.Errorf("certificate renewal failed: %w", rerr))
				backoff = min(backoff*2, time.Minute)
				break
			}
			if serr := c.SetCredentials(n); serr != nil {
				return serr
			}
			p, s.Device = np, np.Device
			continue
		default:
			if !*watch {
				return err
			}
			warnf("sync error (retrying in %s): %v", backoff, err)
			if client.StatusOf(err) == 0 {
				sw.failed(stOffline, err)
			} else {
				sw.failed(stError, err)
			}
			backoff = min(backoff*2, time.Minute)
		}
		if !*watch {
			return nil
		}
		var done bool
		if backoff, done = waitNextCycle(ctx, backoff, *interval, kick, wake); done {
			return nil
		}
		now := time.Now().Round(0)
		woke := now.Sub(lastIter) > 2*backoff+time.Minute || now.Before(lastIter)
		lastIter = now
		if woke || now.Sub(lastCheck) >= certCheckEvery {
			lastCheck = now
			np, err := certCheck(ctx, c, p)
			if err != nil {
				return err
			}
			p = np
		}
	}
}

func syncedOnce(ctx context.Context, root, eng string, c *client.Client, rep vaultsync.Report) {
	_ = (&inboxFetcher{root: root, eng: eng, list: func() broadcastLister { return c }}).fetch(ctx)
	if !rep.Changed() {
		okf("synced: nothing to pull or push")
		return
	}
	msg := fmt.Sprintf("synced: pulled %d, pushed %d", rep.Pulled, rep.Pushed)
	for _, x := range []struct {
		n    int
		what string
	}{{rep.Deleted, "deleted"}, {rep.Merged, "merged"}, {rep.Conflicts, "conflicts"}, {rep.Reverted, "reverted"}, {rep.Skipped, "skipped"}} {
		if x.n > 0 {
			msg += fmt.Sprintf(", %s %d", x.what, x.n)
		}
	}
	okf("%s", msg)
}

var certCheckEvery = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SS_CERT_CHECK_INTERVAL")); err == nil && d > 0 {
		return d
	}
	return time.Hour
}()

func certCheck(ctx context.Context, c *client.Client, p config.Profile) (config.Profile, error) {
	cur := c.Credentials()
	if dp, dc, err := config.LoadProfile(); err == nil && dp.Device == p.Device {
		if dp.Relink != "" {
			return dp, relinkErr(dp)
		}
		if dc.CertPEM != cur.CertPEM && certValid(dc.CertPEM) {
			if err := c.SetCredentials(dc); err == nil {
				logf("using the certificate renewed by another ss process")
				p, cur = dp, dc
			}
		}
	}
	if !needsRenewal(cur.CertPEM) {
		return p, nil
	}
	np, n, err := renewDevice(ctx, p, cur)
	switch {
	case errors.Is(err, errNeedsRelink):
		return np, err
	case err != nil:
		warnf("certificate renewal failed (retrying in %s): %v", certCheckEvery, err)
		return p, nil
	}
	if err := c.SetCredentials(n); err != nil {
		warnf("renewed certificate unusable: %v", err)
		return np, nil
	}
	if _, na, ok := certTimes(n.CertPEM); ok {
		logf("renewed this device's certificate (valid until %s)", na.Local().Format("2 Jan 2006 15:04"))
	}
	return np, nil
}

func liveUpdates(ctx context.Context, cur *atomic.Pointer[client.Client], eng string, wake, fetch, announced chan<- struct{}, onLive func(bool)) {
	poke := func(ch chan<- struct{}) {
		if ch == nil {
			return
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	const minWait, maxWait = time.Second, time.Minute
	wait := minWait
	on := false
	setLive := func(v bool) {
		on = v
		if onLive != nil {
			onLive(v)
		}
	}
	for {
		started := time.Now()
		err := cur.Load().Events(ctx, eng, time.Minute, func(name, _ string) {
			switch name {
			case "hello":
				if !on {
					setLive(true)
					logf("live updates on")
				}
				poke(wake)
				poke(fetch)
			case "broadcast":
				poke(announced)
			default:
				poke(wake)
			}
		})
		if ctx.Err() != nil {
			return
		}
		switch client.StatusOf(err) {
		case http.StatusForbidden, http.StatusNotFound, http.StatusLocked:
			setLive(false)
			logf("live updates off (%v); polling only", err)
			return
		}
		if errors.Is(err, io.EOF) && time.Since(started) > 30*time.Second {

			wait = minWait
			continue
		}
		if on {
			setLive(false)
			warnf("live updates lost (%v); polling until they're back", err)
		}
		if time.Since(started) > 30*time.Second {
			wait = minWait
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxWait)
	}
}

type statusJSON struct {
	Engagement string      `json:"engagement"`
	Folder     string      `json:"folder"`
	Operator   string      `json:"operator"`
	Files      int         `json:"files"`
	Owners     []ownerJSON `json:"owners"`
	Device     deviceJSON  `json:"device"`
	Sync       bool        `json:"sync_running"`
	Held       *heldJSON   `json:"held_deletes,omitempty"`
}

type ownerJSON struct {
	Operator string `json:"operator"`
	Files    int    `json:"files"`
}

type deviceJSON struct {
	State      string `json:"state"`
	ValidUntil string `json:"valid_until,omitempty"`
	Text       string `json:"text"`
}

func deviceInfo(p config.Profile, certPEM string, err error) deviceJSON {
	if err != nil {
		return deviceJSON{State: "none", Text: "not logged in"}
	}
	d := deviceJSON{Text: deviceStatus(p, certPEM)}
	_, na, ok := certTimes(certPEM)
	if ok {
		d.ValidUntil = na.UTC().Format(time.RFC3339)
	}
	switch {
	case p.Relink != "":
		d.State = "relink"
	case !ok:
		d.State = "none"
	case !time.Now().Before(na):
		d.State = "expired"
	case needsRenewal(certPEM):
		d.State = "renewing"
	default:
		d.State = "ok"
	}
	return d
}

func cmdStatus(ctx context.Context, args []string) error {
	fs := newFlags("status")
	asJSON := fs.Bool("json", false, "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("status", fs.Args())
	}
	root, vc, err := findVaultAt(*vaultFlag)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(root, vaultsync.StateDir, "state.json"))
	if err != nil {
		return err
	}
	var st vaultsync.State
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	owners := map[string]int{}
	for _, e := range st.Files {
		owners[e.Owner]++
	}
	checkDevice(ctx)
	held := vaultsync.HeldDeletes(root)
	if *asJSON {
		p, creds, perr := config.LoadProfile()
		out := statusJSON{Engagement: vc.Engagement, Folder: root, Operator: st.Operator, Files: len(st.Files),
			Owners: []ownerJSON{}, Device: deviceInfo(p, creds.CertPEM, perr), Sync: vault.SyncRunning(root)}
		for o, n := range owners {
			out.Owners = append(out.Owners, ownerJSON{Operator: o, Files: n})
		}
		if held.Deletes > 0 {
			out.Held = &heldJSON{Deletes: held.Deletes, Tracked: held.Tracked, Folder: held.Folder}
		}
		sort.Slice(out.Owners, func(i, j int) bool {
			a, b := out.Owners[i], out.Owners[j]
			return a.Files > b.Files || (a.Files == b.Files && a.Operator < b.Operator)
		})
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	device := dim("not logged in")
	if p, creds, err := config.LoadProfile(); err == nil {
		device = deviceStatus(p, creds.CertPEM)
		if p.Relink != "" {
			device = accent(device + ": ss login " + serverName(p.PublicURL) + " <new device code>")
		}
	}
	fmt.Println(bold(vc.Engagement))
	kv(os.Stdout, [2]string{"folder", root}, [2]string{"you", st.Operator}, [2]string{"files", fmt.Sprint(len(st.Files))},
		[2]string{"device", device},
		[2]string{"sync", map[bool]string{true: green("running in the background"), false: dim("not running (ss sync --start, or start an agent / terminal)")}[vault.SyncRunning(root)]})
	if held.Deletes > 0 {
		kv(os.Stdout, [2]string{"deletes", accent(fmt.Sprintf("%d on hold (of %d files): put them back, or run ss sync --allow-deletes", held.Deletes, held.Tracked))})
	}
	names := make([]string, 0, len(owners))
	for o := range owners {
		names = append(names, o)
	}
	sort.Strings(names)
	var rows [][]string
	for _, o := range names {
		rows = append(rows, []string{o, fmt.Sprint(owners[o])})
	}
	if len(rows) > 0 {
		fmt.Println()
		table(os.Stdout, []string{"Owner", "Files"}, rows)
	}
	return nil
}

func ensureSyncDaemon(ctx context.Context, v vault.Info) error {
	if vault.SyncRunning(v.Root) {
		return nil
	}
	fail := func(err error) error { return fmt.Errorf("background sync not started: %w", err) }
	if os.Getenv("SS_NO_BACKGROUND_SYNC") != "" {
		return errors.New("background sync is turned off here (SS_NO_BACKGROUND_SYNC is set)")
	}

	cfg, err := config.Load()
	if err != nil {
		return fail(err)
	}
	if known := cfg.Vaults[v.Engagement]; known == "" || !samePath(known, v.Root) {
		return fmt.Errorf("not starting background sync for %s: it isn't a folder this machine set up (run `ss open %s`)", v.Root, v.Engagement)
	}
	logPath := filepath.Join(v.Root, vaultsync.StateDir, "sync.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 4<<20 {
		_ = os.Rename(logPath, logPath+".1")
	}
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(err)
	}
	defer logf.Close()

	cmd := exec.CommandContext(context.WithoutCancel(ctx), selfPath(), "sync", "--watch")
	cmd.Dir = v.Root
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	_ = cmd.Process.Release()
	fmt.Fprintf(os.Stderr, "%s background sync started (log: %s)\n", paint(colorErr, "32", "✓"), filepath.Join(vaultsync.StateDir, "sync.log"))
	return nil
}

func startSync(ctx context.Context, v vault.Info) {
	if os.Getenv("SS_NO_BACKGROUND_SYNC") != "" {
		return
	}
	if err := ensureSyncDaemon(ctx, v); err != nil {
		fmt.Fprintln(os.Stderr, "ss:", err)
	}
}

func kickFile(root string) string { return filepath.Join(root, vaultsync.StateDir, "sync.now") }

func kickSync(root string) error {
	return os.WriteFile(kickFile(root), []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o600)
}

func watchKick(ctx context.Context, root string, kicks ...chan<- struct{}) {
	mtime := func() time.Time {
		fi, err := os.Stat(kickFile(root))
		if err != nil {
			return time.Time{}
		}
		return fi.ModTime()
	}
	last := mtime()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if m := mtime(); !m.Equal(last) {
				last = m
				for _, kick := range kicks {
					select {
					case kick <- struct{}{}:
					default:
					}
				}
			}
		}
	}
}
