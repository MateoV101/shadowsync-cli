package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/team"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func loadVault(start string) (vault.Info, error) {
	var login *config.Profile
	if p, _, err := config.LoadProfile(); err == nil {
		login = &p
	}
	return vault.Load(start, login)
}

func findVault() (string, vault.Config, error) {
	return findVaultAt("")
}

func findVaultAt(flagVal string) (string, vault.Config, error) {
	dir, _ := os.Getwd()
	if flagVal != "" {
		d, err := filepath.Abs(config.ExpandHome(flagVal))
		if err != nil {
			return "", vault.Config{}, err
		}
		dir = d
	}
	return vault.RootFrom(dir)
}

func relUnder(root, p string) (string, bool) {
	inside := func(p string) (string, bool) {
		r, err := filepath.Rel(root, p)
		return r, err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
	}
	if r, ok := inside(p); ok {
		return r, true
	}
	for d, rest := filepath.Clean(p), ""; ; {
		if resolved, err := filepath.EvalSymlinks(d); err == nil {
			return inside(filepath.Join(resolved, rest))
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		rest, d = filepath.Join(filepath.Base(d), rest), parent
	}
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

func vaultFromFlag(flagVal string) (vault.Info, error) {
	return loadVault(firstNonEmpty(flagVal, os.Getenv("SS_VAULT"), "."))
}

func selfPath() string {
	p, err := os.Executable()
	if err != nil {
		return "ss"
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func refreshRole(ctx context.Context, v vault.Info) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, _, err := connect(ctx)
	if errors.Is(err, errNeedsRelink) {
		warnRelink(err)
	}
	if err == nil {
		if me, err := c.Me(ctx); err == nil {
			role := ""
			for _, m := range me.Memberships {
				if m.Engagement == v.Engagement {
					role = m.Role
				}
			}
			vault.SaveRole(v.Root, role)
			return role
		}
	}
	return vault.SavedRole(v.Root)
}

func warnRelink(err error) {
	fmt.Fprintln(os.Stderr, "ss: "+err.Error())
	var he hinter
	if errors.As(err, &he) {
		for _, h := range he.Hints() {
			fmt.Fprintln(os.Stderr, "    "+h)
		}
	}
}

func checkDevice(ctx context.Context) {
	p, creds, err := config.LoadProfile()
	switch {
	case err != nil:
		return
	case p.Relink != "":
		warnRelink(relinkErr(p))
		return
	case !needsRenewal(creds.CertPEM):
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, _, err := connect(ctx); errors.Is(err, errNeedsRelink) {
		warnRelink(err)
	}
}

func cmdVault(_ context.Context, args []string) error {
	switch {
	case len(args) == 0:
		return usageError("vault", "missing subcommand: check")
	case args[0] != "check":
		return usageError("vault", "unknown subcommand "+strconvQuote(args[0]))
	}
	fs := newFlags("vault check")
	asJSON := fs.Bool("json", false, "")
	vaultFlag := fs.String("vault", "", "")
	if err := parseArgs(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("vault", fs.Args())
	}
	root, _, err := findVaultAt(firstNonEmpty(*vaultFlag, os.Getenv("SS_VAULT")))
	if err != nil {
		return err
	}
	rep, err := team.Check(root)
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Print(checkText(rep))
	}
	if len(rep.Issues) > 0 {
		return &exitError{code: 1}
	}
	return nil
}

func checkText(rep team.CheckReport) string {
	var b strings.Builder
	for _, k := range team.IssueKinds {
		var lines []string
		for _, i := range rep.Issues {
			if i.Kind == k.Kind {
				lines = append(lines, "  "+i.Path+": "+i.Detail)
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "%s (%d)\n%s\n\n", bold(k.Title), len(lines), strings.Join(lines, "\n"))
		}
	}
	switch {
	case len(rep.Issues) == 0:
		fmt.Fprintf(&b, "%d notes checked: no problems.\n", rep.Notes)
	default:
		fmt.Fprintf(&b, "%d notes checked: %d problems.\n", rep.Notes, len(rep.Issues))
	}
	if rep.Truncated {
		b.WriteString("The vault is too big to check in full: some notes were skipped.\n")
	}
	return b.String()
}
