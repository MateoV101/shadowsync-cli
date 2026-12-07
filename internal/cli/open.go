package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
	"github.com/MateoV101/shadowsync-cli/internal/scaffold"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

func setupVault(ctx context.Context, c *client.Client, p config.Profile, eng, root string) error {
	if vc, err := vault.ReadConfig(root); err == nil {
		if vc.Engagement != eng {
			return fmt.Errorf("%s is already the folder of engagement %q", root, vc.Engagement)
		}
		if vc.Operator != "" && vc.Operator != p.Operator {
			return fmt.Errorf("%s belongs to %s on this machine, not %s", root, vc.Operator, p.Operator)
		}
	}
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	myRole := ""
	for _, m := range me.Memberships {
		if m.Engagement == eng {
			myRole = m.Role
		}
	}
	if myRole == "" {
		return fmt.Errorf("you (%s) are not on engagement %q: ask its owner to add you (ss eng user add %s --eng %s)", p.Operator, eng, p.Operator, eng)
	}
	if err := vault.WriteConfig(root, vault.Config{Engagement: eng, Operator: p.Operator}); err != nil {
		return err
	}
	if err := vault.Remember(eng, root); err != nil {
		return err
	}
	lock, locked, err := filelock.TryLock(vault.LockPath(root))
	if err != nil {
		return err
	}
	if locked {
		defer lock.Close()
	} else {
		fmt.Println(dim("Background sync is already running for this folder; it does the syncing."))
	}
	s, err := vaultsync.Open(root, eng, p.Operator, c, p.Device)
	if err != nil {
		return err
	}
	defer s.Close()
	s.Log = logf
	s.Secrets = deviceKeyNeedles
	cycle := func() (vaultsync.Report, error) {
		if !locked {
			return vaultsync.Report{}, nil
		}
		return s.Cycle(ctx)
	}

	rep, err := cycle()
	if err != nil {
		return err
	}

	if myRole == "lead" {
		if wrote, err := scaffold.Write(root, eng, p.Operator, time.Now()); err != nil {
			warnf("scaffold: %v", err)
		} else if len(wrote) > 0 {
			okf("Created %s.", strings.Join(wrote, ", "))
			fmt.Println(dim("As the owner, fill in ") + scaffold.ObjectivePath + dim(" and the in_scope / out_of_scope lists in ") + scaffold.ScopePath)
		}
	}
	vault.SaveRole(root, myRole)
	if myRole == "viewer" {
		fmt.Println(dim("You are a viewer on this engagement: the folder is read-only."))
	} else {
		for k, v := range scaffold.Skeleton(p.Operator, time.Now()) {
			f := filepath.Join(root, filepath.FromSlash(k))
			if _, err := os.Stat(f); errors.Is(err, os.ErrNotExist) {
				_ = os.MkdirAll(filepath.Dir(f), 0o755)
				_ = os.WriteFile(f, []byte(v), 0o644)
			}
		}
	}
	rep2, err := cycle()
	if err != nil {
		return err
	}
	okf("%s is ready at %s %s", bold(eng), root, dim(fmt.Sprintf("(%d files pulled, %d pushed)", rep.Pulled+rep2.Pulled, rep.Pushed+rep2.Pushed)))
	return nil
}

func cmdOpen(ctx context.Context, args []string) error {
	fs := newFlags("open")
	noLaunch := fs.Bool("no-launch", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return extraArgs("open", fs.Args()[1:])
	}
	var root string
	if fs.NArg() == 0 {
		r, _, err := findVault()
		if err != nil {
			return usageError("open", "missing <engagement>: name one, or run it inside an engagement folder")
		}
		root = r
	} else {
		eng := fs.Arg(0)
		if !pathnorm.ValidEngagement(eng) {
			return usageError("open", "invalid engagement id "+strconvQuote(eng))
		}
		var err error
		if root, err = vault.PathFor(eng); err != nil {
			return err
		}
		if _, err := vault.ReadConfig(root); err != nil {
			c, p, err := connect(ctx)
			if err != nil {
				return err
			}
			if err := setupVault(ctx, c, p, eng, root); err != nil {
				return err
			}
		}
	}
	v, err := loadVault(root)
	if err != nil {
		return err
	}
	if p, _, err := config.LoadProfile(); err == nil && v.Operator != p.Operator {
		return fmt.Errorf("%s belongs to %s, but this machine is logged in as %s", root, v.Operator, p.Operator)
	}
	checkDevice(ctx)
	if err := vault.Remember(v.Engagement, v.Root); err != nil {
		return err
	}
	if err := provisionObsidian(v); err != nil {
		return err
	}
	okf("Obsidian set up")
	if *noLaunch || os.Getenv("SS_NO_LAUNCH") != "" {
		fmt.Println(dim("Folder: ") + v.Root)
		nextf("cd " + shQuote(v.Root) + " && ss claude")
		return nil
	}
	return openInObsidian(v, obsidianOS{ctx: ctx}, interactive(), func(q string) bool {
		ans, err := readLine("  " + q + " [Y/n] ")
		return err == nil && (ans == "" || strings.EqualFold(ans, "y") || strings.EqualFold(ans, "yes"))
	})
}

var obsidianQuitWait = 20 * time.Second

type obsidianApp interface {
	Running() bool
	Quit() error
	Register(root string) error
	Registered(root string) bool
	Open(root string) error
}

type obsidianOS struct{ ctx context.Context }

func (o obsidianOS) Running() bool { return obsidianRunning(o.ctx) }

func (o obsidianOS) Quit() error { return quitObsidian(o.ctx) }

func (o obsidianOS) Register(root string) error {
	_, err := registerVault(o.ctx, root)
	return err
}

func (obsidianOS) Registered(root string) bool {
	for _, p := range registeredVaults() {
		if filepath.Clean(p) == filepath.Clean(root) {
			return true
		}
	}
	return false
}

func (o obsidianOS) Open(root string) error {
	return openURI(o.ctx, "obsidian://open?path="+url.PathEscape(root))
}

func openInObsidian(v vault.Info, app obsidianApp, canAsk bool, ask func(string) bool) error {
	manual := func() error {
		fmt.Printf("%s Obsidian is open, so %s can't be added to it automatically.\n", accent("!"), v.Engagement)
		fmt.Println(dim("  In Obsidian: vault switcher (bottom left) → Open folder as vault → ") + v.Root)
		fmt.Println(dim("  Or quit Obsidian and run ") + accent("ss open "+v.Engagement) + dim(" again. You only do this once per engagement."))
		return nil
	}
	if !app.Registered(v.Root) && app.Running() {
		if !canAsk || !ask("Obsidian is open. Restart it to add "+v.Engagement+"? Your open vaults come back.") {
			return manual()
		}
		if err := app.Quit(); err != nil {
			fmt.Println(dim("  Couldn't quit Obsidian: " + err.Error()))
			return manual()
		}
		deadline := time.Now().Add(obsidianQuitWait)
		for app.Running() {
			if time.Now().After(deadline) {
				fmt.Println(dim("  Obsidian is still running (an unsaved dialog?)."))
				return manual()
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	if !app.Registered(v.Root) {
		if err := app.Register(v.Root); err != nil {
			return manual()
		}
	}
	if err := app.Open(v.Root); err != nil {
		fmt.Printf("%s Couldn't launch Obsidian (%v): open %s as a vault in it.\n", accent("!"), err, v.Root)
		return nil
	}
	okf("Opening %s in Obsidian.", bold(v.Engagement))
	fmt.Println(dim("  The first time, choose \"Trust author and enable plugins\" so the ShadowSync plugin starts."))
	return nil
}
