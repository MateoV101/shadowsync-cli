package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
	"github.com/MateoV101/shadowsync-cli/internal/vault"

	"github.com/MateoV101/shadowsync-cli/internal/client"
)

func defaultEng(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	if v, err := loadVault("."); err == nil {
		return v.Engagement, nil
	}
	return "", hintErr("not inside an engagement folder", "cd into one, or pass --eng <engagement>")
}

func explain(err error) error {
	switch client.StatusOf(err) {
	case http.StatusForbidden:
		return fmt.Errorf("not allowed: %w", err)
	case http.StatusNotFound:
		return fmt.Errorf("not found: %w", err)
	}
	return err
}

var (
	engUsages = map[string]string{
		"list":    "ss eng list [--json]",
		"create":  "ss eng create <id>",
		"members": "ss eng members [--eng <id>] [--json]",
		"user":    "ss eng user add|remove <user> [--role <role>] [--eng <id>] [--yes]",
		"team":    "ss eng team add|remove <team> [--role <role>] [--eng <id>] [--yes]",
		"archive": "ss eng archive <id> [--yes]",
		"restore": "ss eng restore <id>",
		"export":  "ss eng export [<id>] [-o, --output <file>]",
	}
	teamUsages = map[string]string{
		"list":   "ss team list [--json]",
		"create": "ss team create <team>",
		"add":    "ss team add <team> <user>...",
		"remove": "ss team remove <team> <user>",
		"delete": "ss team delete <team> [--yes]",
	}
)

func engUsageErr(sub, msg string) error {
	return usageError("eng", msg, engUsages[sub])
}

func teamUsageErr(sub, msg string) error {
	return usageError("teams", msg, teamUsages[sub])
}

func confirm(yes bool, action, detail, retry, typed string) error {
	if yes {
		return nil
	}
	if !interactive() {
		hint := "Run it in a terminal to confirm, or add --yes:  " + retry
		if !canPrompt {
			hint = "Add --yes to confirm:  " + retry
		}
		return &exitError{code: 2, err: hintErr("won't "+action+" without confirmation", hint)}
	}
	what := strings.ToUpper(action[:1]) + action[1:] + detail
	if typed != "" {
		ans, err := readLine("  " + what + ". Type " + typed + " to confirm: ")
		if err != nil || ans != typed {
			return errors.New("cancelled: nothing changed")
		}
		return nil
	}
	ans, err := readLine("  " + what + "? [y/N] ")
	if err != nil || !strings.HasPrefix(strings.ToLower(ans), "y") {
		return errors.New("cancelled: nothing changed")
	}
	return nil
}

func cmdEng(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("eng", "missing subcommand: list, create, members, user, team, archive, restore or export")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		return engList(ctx, rest)
	case "create":
		return engCreate(ctx, rest)
	case "members":
		return engMembers(ctx, rest)
	case "user", "team":
		return engGrant(ctx, sub, rest)
	case "archive", "restore", "export":
		return cmdEngArchive(ctx, sub, rest)
	}
	return usageError("eng", "unknown subcommand "+strconvQuote(sub))
}

func engList(ctx context.Context, args []string) error {
	fs := newFlags("eng list")
	asJSON := fs.Bool("json", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("eng", fs.Args(), engUsages["list"])
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	es, err := c.ListEngagements(ctx)
	if err != nil {
		return explain(err)
	}
	if *asJSON {
		type row struct {
			ID      string `json:"id"`
			Role    string `json:"role"`
			State   string `json:"state"`
			Members int    `json:"members"`
		}
		out := []row{}
		for _, e := range es {
			out = append(out, row{ID: e.ID, Role: roleLabel(e.Role), State: e.State, Members: e.Members})
		}
		return printJSON(out)
	}
	if len(es) == 0 {
		fmt.Println(dim("No engagements yet. Create one with ") + accent("ss eng create <id>"))
		return nil
	}
	var rows [][]string
	for _, e := range es {
		role := roleLabel(e.Role)
		if role == "" {
			role = dim("— (admin)")
		}
		state := e.State
		if state == "active" {
			state = green(state)
		}
		rows = append(rows, []string{e.ID, role, state, fmt.Sprint(e.Members)})
	}
	table(os.Stdout, []string{"Engagement", "Your role", "State", "Members"}, rows)
	return nil
}

func engCreate(ctx context.Context, args []string) error {
	fs := newFlags("eng create")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return extraArgs("eng", fs.Args()[1:], engUsages["create"])
	}
	id := fs.Arg(0)
	if id == "" && interactive() {
		var err error
		if id, err = readLine("  Engagement id (lowercase letters, digits, - and _): "); err != nil {
			return err
		}
	}
	if id == "" {
		return engUsageErr("create", "missing <id>")
	}
	if !pathnorm.ValidEngagement(id) {
		return engUsageErr("create", "invalid engagement id "+strconvQuote(id)+": use lowercase letters, digits, - and _")
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	if err := c.CreateEngagement(ctx, id); err != nil {
		return explain(err)
	}
	okf("Created engagement %s; you are its owner.", bold(id))
	p, _, err := config.LoadProfile()
	var root string
	if err == nil {
		root, err = vault.PathFor(id)
	}
	if err == nil {
		err = setupVault(ctx, c, p, id, root)
	}
	if err != nil {
		return fmt.Errorf("created, but setting up the folder failed (retry with ss open %s): %w", id, err)
	}
	nextf("ss open " + id)
	return nil
}

func engMembers(ctx context.Context, args []string) error {
	fs := newFlags("eng members")
	engF := fs.String("eng", "", "")
	asJSON := fs.Bool("json", false, "")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return extraArgs("eng", fs.Args(), engUsages["members"])
	}
	eng, err := defaultEng(*engF)
	if err != nil {
		return err
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	m, err := c.EngagementMembers(ctx, eng)
	if err != nil {
		return explain(err)
	}
	via := map[string][]string{}
	for _, g := range m.Grants {
		src := "direct"
		if t, ok := strings.CutPrefix(g.Source, "team:"); ok {
			src = "@" + t
		}
		if g.Role != m.Members[g.Operator] {
			src += " (" + roleLabel(g.Role) + ")"
		}
		via[g.Operator] = append(via[g.Operator], src)
	}
	names := make([]string, 0, len(m.Members))
	for n := range m.Members {
		names = append(names, n)
	}
	sort.Strings(names)
	teams := make([]string, 0, len(m.Teams))
	for t := range m.Teams {
		teams = append(teams, t)
	}
	sort.Strings(teams)
	if *asJSON {
		type member struct {
			User      string   `json:"user"`
			Role      string   `json:"role"`
			GrantedBy []string `json:"granted_by"`
		}
		type team struct {
			Team string `json:"team"`
			Role string `json:"role"`
		}
		ms, ts := []member{}, []team{}
		for _, n := range names {
			ms = append(ms, member{User: n, Role: roleLabel(m.Members[n]), GrantedBy: append([]string{}, via[n]...)})
		}
		for _, t := range teams {
			ts = append(ts, team{Team: t, Role: roleLabel(m.Teams[t])})
		}
		return printJSON(map[string]any{"engagement": eng, "members": ms, "teams": ts})
	}
	heading("Members of " + eng)
	var rows [][]string
	for _, n := range names {
		rows = append(rows, []string{n, roleLabel(m.Members[n]), strings.Join(via[n], ", ")})
	}
	table(os.Stdout, []string{"User", "Role", "Granted by"}, rows)
	if len(teams) > 0 {
		fmt.Println()
		heading("Teams on " + eng)
		var trs [][]string
		for _, t := range teams {
			trs = append(trs, []string{"@" + t, roleLabel(m.Teams[t])})
		}
		table(os.Stdout, []string{"Team", "Role"}, trs)
	}
	return nil
}

func engGrant(ctx context.Context, sub string, args []string) error {
	if len(args) == 0 {
		return engUsageErr(sub, "missing action: add or remove")
	}
	action := args[0]
	switch action {
	case "add":
	case "remove", "rm":
		action = "remove"
	default:
		return engUsageErr(sub, "unknown action "+strconvQuote(action)+": use add or remove")
	}
	fs := newFlags("eng " + sub + " " + action)
	engF := fs.String("eng", "", "")
	var roleF *string
	yes := new(bool)
	if action == "add" {
		roleF = fs.String("role", "operator", "")
	} else {
		fs.BoolVar(yes, "yes", false, "")
		fs.BoolVar(yes, "y", false, "")
	}
	if err := parseArgs(fs, args[1:]); err != nil {
		return err
	}
	switch {
	case fs.NArg() == 0:
		return engUsageErr(sub, "missing <"+sub+">")
	case fs.NArg() > 1:
		return extraArgs("eng", fs.Args()[1:], engUsages[sub])
	}
	role := ""
	if roleF != nil {
		role = *roleF
		if role == "lead" && sub == "user" {
			role = "owner"
		}
		valid := []string{"operator", "viewer", "owner"}
		if sub == "team" {
			valid = valid[:2]
		}
		if !slices.Contains(valid, role) {
			msg := "--role must be operator, viewer or owner"
			if sub == "team" {
				msg = "teams can only grant operator or viewer"
			}
			return engUsageErr(sub, msg)
		}
		if role == "owner" {
			role = "lead"
		}
	}
	eng, err := defaultEng(*engF)
	if err != nil {
		return err
	}
	name := strings.TrimPrefix(fs.Arg(0), "@")
	label := name
	if sub == "team" {
		label = "@" + name
	}
	if action == "remove" {
		retry := "ss eng " + sub + " remove " + fs.Arg(0) + " --eng " + eng + " --yes"
		if err := confirm(*yes, "remove "+label+" from "+eng, "", retry, ""); err != nil {
			return err
		}
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	switch {
	case sub == "team" && action == "add":
		err = c.SetTeamRole(ctx, eng, name, role)
	case sub == "team":
		err = c.DetachTeam(ctx, eng, name)
	case action == "add":
		err = c.SetMember(ctx, eng, name, role)
	default:
		var note string
		if note, err = c.RemoveMember(ctx, eng, name); err == nil && note != "" {
			defer fmt.Println(dim("Note: " + note))
		}
	}
	if err != nil {
		return explain(err)
	}
	if action == "add" {
		okf("%s is now %s on %s.", label, roleLabel(role), eng)
	} else {
		okf("Removed %s from %s.", label, eng)
	}
	return nil
}

func roleLabel(r string) string {
	if r == "lead" {
		return "owner"
	}
	return r
}

func cmdTeam(ctx context.Context, args []string) error {
	sub := args[0]
	if sub == "rm" {
		sub = "remove"
	}
	fs := newFlags("teams " + sub)
	asJSON, yes := new(bool), new(bool)
	switch sub {
	case "list":
		fs.BoolVar(asJSON, "json", false, "")
	case "delete":
		fs.BoolVar(yes, "yes", false, "")
		fs.BoolVar(yes, "y", false, "")
	}
	if err := parseArgs(fs, args[1:]); err != nil {
		return err
	}
	a := fs.Args()
	want := map[string][2]int{"list": {0, 0}, "create": {1, 1}, "delete": {1, 1}, "add": {2, -1}, "remove": {2, 2}}[sub]
	switch {
	case len(a) < want[0]:
		missing := map[string]string{"create": "<team>", "delete": "<team>", "add": "<team> and at least one <user>", "remove": "<team> and <user>"}[sub]
		return teamUsageErr(sub, "missing "+missing)
	case want[1] >= 0 && len(a) > want[1]:
		return extraArgs("teams", a[want[1]:], teamUsages[sub])
	}
	team := ""
	if len(a) > 0 {
		team = strings.TrimPrefix(a[0], "@")
	}
	if sub == "delete" {
		if err := confirm(*yes, "delete team @"+team, " and the access it gives", "ss team delete "+team+" --yes", ""); err != nil {
			return err
		}
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		ts, err := c.ListTeams(ctx)
		if err != nil {
			return explain(err)
		}
		if *asJSON {
			type row struct {
				Team        string            `json:"team"`
				Members     []string          `json:"members"`
				Engagements map[string]string `json:"engagements"`
			}
			out := []row{}
			for _, t := range ts {
				engs := map[string]string{}
				for e, r := range t.Engagements {
					engs[e] = roleLabel(r)
				}
				out = append(out, row{Team: t.Name, Members: append([]string{}, t.Members...), Engagements: engs})
			}
			return printJSON(out)
		}
		if len(ts) == 0 {
			fmt.Println(dim("No teams yet. Create one with ") + accent("ss team create <name>"))
			return nil
		}
		var rows [][]string
		for _, t := range ts {
			var engs []string
			for e, r := range t.Engagements {
				engs = append(engs, e+" ("+roleLabel(r)+")")
			}
			sort.Strings(engs)
			rows = append(rows, []string{"@" + t.Name, strings.Join(t.Members, ", "), strings.Join(engs, ", ")})
		}
		table(os.Stdout, []string{"Team", "Members", "Engagements"}, rows)
		return nil
	case "create", "delete":
		if sub == "create" {
			err = c.CreateTeam(ctx, team)
		} else {
			err = c.DeleteTeam(ctx, team)
		}
		if err != nil {
			return explain(err)
		}
		okf("Team @%s %sd.", team, sub)
		return nil
	case "add":
		for _, op := range a[1:] {
			if err := c.AddTeamMember(ctx, team, op); err != nil {
				return explain(fmt.Errorf("%s: %w", op, err))
			}
		}
		okf("Added %s to @%s.", strings.Join(a[1:], ", "), team)
		return nil
	}
	if err := c.RemoveTeamMember(ctx, team, a[1]); err != nil {
		return explain(err)
	}
	okf("Removed %s from @%s.", a[1], team)
	return nil
}

func cmdUser(ctx context.Context, args []string) error {
	switch {
	case len(args) == 0:
		return usageError("user", "missing subcommand: create")
	case args[0] != "create":
		return usageError("user", "unknown subcommand "+strconvQuote(args[0]))
	}
	fs := newFlags("user create")
	admin := fs.Bool("admin", false, "")
	if err := parseArgs(fs, args[1:]); err != nil {
		return err
	}
	switch {
	case fs.NArg() == 0:
		return usageError("user", "missing <name>")
	case fs.NArg() > 1:
		return extraArgs("user", fs.Args()[1:])
	}
	c, p, err := connect(ctx)
	if err != nil {
		return err
	}
	out, err := c.CreateUser(ctx, fs.Arg(0), *admin)
	if err != nil {
		return explain(err)
	}
	console := consoleURLFor(p.PublicURL)
	kind := "user"
	if out.Admin {
		kind = "admin"
	}
	fmt.Fprintf(os.Stderr, "%s Created %s %s. Temporary password (shown once, send it privately):\n\n", paint(colorErr, "32", "✓"), kind, out.Operator)
	fmt.Println(out.TemporaryPassword)
	d := func(s string) string { return paint(colorErr, "2", s) }
	fmt.Fprintf(os.Stderr, "\n%s\n  1. sign in at %s and choose their own password\n  2. add their machine under Account → Devices → Add device\n  3. on that machine: ss login %s <their code>\n  4. ss open <engagement>, once you've given them access:\n     ss eng user add %s --eng <engagement>\n",
		d("What they do next:"), console, serverName(p.PublicURL), out.Operator)
	return nil
}

func cmdEngArchive(ctx context.Context, sub string, args []string) error {
	fs := newFlags("eng " + sub)
	yes := new(bool)
	var out string
	switch sub {
	case "archive":
		fs.BoolVar(yes, "yes", false, "")
		fs.BoolVar(yes, "y", false, "")
	case "export":
		fs.StringVar(&out, "o", "", "")
		fs.StringVar(&out, "output", "", "")
	}
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return extraArgs("eng", fs.Args()[1:], engUsages[sub])
	}
	eng := fs.Arg(0)
	switch {
	case eng == "" && sub == "export":
		var err error
		if eng, err = defaultEng(""); err != nil {
			return err
		}
	case eng == "":
		return engUsageErr(sub, "missing <id>")
	}
	if sub == "archive" {
		if err := confirm(*yes, "archive "+eng, ": it becomes read-only for everyone until an admin restores it", "ss eng archive "+eng+" --yes", eng); err != nil {
			return err
		}
	}
	c, _, err := connect(ctx)
	if err != nil {
		return err
	}
	j, err := c.StartJob(ctx, eng, sub)
	if err != nil {
		return explain(err)
	}
	j, err = c.WaitJob(ctx, j.ID, func(p string) {
		if p != "" {
			fmt.Fprintln(os.Stderr, "  "+p)
		}
	})
	if err != nil {
		return err
	}
	num := func(k string) int64 { f, _ := j.Result[k].(float64); return int64(f) }
	switch sub {
	case "archive":
		live, arch := num("live_stored_bytes"), num("archive_bytes")
		saved := ""
		if live > 0 {
			saved = fmt.Sprintf(" (%.0f%% smaller)", 100*(1-float64(arch)/float64(live)))
		}
		fmt.Printf("Archived %s: %d files, %s stored as a %s archive%s; freed %s.\n", eng, num("files"),
			human(live), human(arch), saved, human(num("freed_bytes")))
		fmt.Println("It is read-only until an admin runs: ss eng restore " + eng)
	case "restore":
		fmt.Printf("Restored %s: %d files are live again. Members can sync.\n", eng, num("files"))
	case "export":
		if out == "" {
			out, _ = j.Result["filename"].(string)
		}
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		n, err := c.DownloadExport(ctx, j.ID, f)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out)
			return explain(err)
		}
		fmt.Printf("Exported %s to %s (%s).\n", eng, out, human(n))
	}
	return nil
}

func human(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for m := n / u; m >= u; m /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(d), "KMGTPE"[e])
}
