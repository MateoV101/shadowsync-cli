package cli

//go:generate sh -c "cd ../.. && python3 scripts/brand/make-banner.py"

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/vault"

	"github.com/MateoV101/shadowsync-cli/internal/client"
)

type homeItem struct {
	args []string
	show string
	desc string
	ask  func() ([]string, bool)
}

type homeState struct {
	loggedIn bool
	who      string
	server   string
	offline  string
	engs     []client.Membership
	here     *vault.Info
	update   string
}

func loadHomeState(ctx context.Context) homeState {
	var st homeState
	p, _, err := config.LoadProfile()
	if err != nil {
		return st
	}
	st.loggedIn, st.who, st.server = true, p.Operator, serverName(p.PublicURL)
	if v, err := loadVault("."); err == nil {
		st.here = &v
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c, _, err := connect(ctx)
	if err == nil {
		var me client.Me
		if me, err = c.Me(ctx); err == nil {
			st.engs = me.Memberships
			st.update = updateNotice(me.Versions)
			return st
		}
	}
	st.offline = "server unreachable"
	return st
}

func versionLine(st homeState) string {
	if st.update == "" {
		return dim(versionLabel())
	}
	return dim(versionLabel()) + "  " + accent("● "+st.update)
}

func updateNotice(b *client.VersionsBrief) string {
	switch {
	case b == nil:
		return ""
	case b.Client.Required && b.RecommendedSS != "":
		return "this server needs ss " + b.RecommendedSS + ": run ss update"
	case b.Client.Required:
		return "this server doesn't accept this ss; ask your admin"
	case b.Client.UpdateAvailable && b.RecommendedSS != "":
		return "update available: " + b.RecommendedSS + ", run ss update"
	}
	return ""
}

func homeItems(st homeState) []homeItem {
	if !st.loggedIn {
		return []homeItem{
			{args: []string{"login"}, show: "ss login", desc: "log this machine in"},
			{args: []string{"help"}, show: "ss help", desc: "view all commands"},
		}
	}
	var items []homeItem
	if v := st.here; v != nil {
		items = append(items,
			homeItem{args: []string{"claude"}, show: "ss claude", desc: "Claude Code in " + v.Engagement},
			homeItem{args: []string{"codex"}, show: "ss codex", desc: "Codex in " + v.Engagement},
			homeItem{args: []string{"terminal"}, show: "ss terminal", desc: "a recorded terminal"},
			homeItem{args: []string{"open"}, show: "ss open", desc: "open " + v.Engagement + " in Obsidian"},
			homeItem{args: []string{"team"}, show: "ss team", desc: "who is doing what"},
		)
	}
	shown := 0
	for _, m := range st.engs {
		if st.here != nil && m.Engagement == st.here.Engagement {
			continue
		}
		if shown == 5 {
			items = append(items, homeItem{args: []string{"whoami"}, show: "ss whoami", desc: fmt.Sprintf("all %d engagements", len(st.engs))})
			break
		}
		desc := "set up and open in Obsidian"
		if _, ok := vault.Local(m.Engagement); ok {
			desc = "open in Obsidian"
		}
		items = append(items, homeItem{args: []string{"open", m.Engagement}, show: "ss open " + m.Engagement, desc: desc + dim(" · "+roleLabel(m.Role))})
		shown++
	}
	items = append(items,
		homeItem{show: "ss eng create <id>", desc: "start a new engagement", ask: func() ([]string, bool) {
			id, err := readLine("  Engagement id: ")
			return []string{"eng", "create", id}, err == nil && id != ""
		}},
		homeItem{args: []string{"help"}, show: "ss help", desc: "view all commands"},
	)
	return items
}

func homeLines(st homeState, items []homeItem, sel, width int) []string {
	tagline := []string{"Shared context for offensive security teams and their AI agents"}
	if width > 0 && width < 68 {
		tagline = []string{"Shared context for offensive security teams", "and their AI agents"}
	}
	title := append(append([]string{paint(colorOut, "1;38;5;208", "ShadowSync")}, tagline...), "", versionLine(st), dim(strings.Repeat("─", 40)))
	switch {
	case !st.loggedIn:
		title = append(title, "Not logged in", "", bold("Get started"))
	default:
		who := bold(st.who) + dim(" @ "+st.server)
		if st.offline != "" {
			who += "  " + accent("● "+st.offline)
		} else {
			who += "  " + green("●") + dim(" connected")
		}
		title = append(title, who)
		if st.here != nil {
			title = append(title, dim("in ")+st.here.Engagement+dim(" · "+st.here.Root))
		} else {
			title = append(title, "")
		}
		title = append(title, "", bold("What next"))
	}
	right := append([]string{}, title...)
	right = append(right, "")
	w := 0
	for _, it := range items {
		w = max(w, len(it.show))
	}
	for i, it := range items {
		show := it.show + strings.Repeat(" ", w-len(it.show))
		if i == sel {
			right = append(right, accent("› "+show)+"   "+it.desc)
		} else {
			right = append(right, "  "+show+"   "+dim(it.desc))
		}
	}
	right = append(right, "", dim("↑/↓ to move · enter to run · q to quit"))

	art, artW := homeArt, homeArtWidth
	textW := 0
	for _, r := range right {
		textW = max(textW, visibleLen(r))
	}
	if w := width; w > 0 {
		switch {
		case w >= homeArtWidth+textW+8:
		case w >= bannerWidth+textW+8:
			art, artW = bannerArt, bannerWidth
		default:
			art, artW = nil, 0
		}
	}
	var out []string
	rows := max(len(art), len(right))
	top := max(0, (len(art)-len(right))/2)
	for i := range rows {
		left := ""
		if i < len(art) {
			left = art[i]
		}
		r := ""
		if j := i - top; j >= 0 && j < len(right) {
			r = right[j]
		}
		if art == nil {
			out = append(out, "  "+r)
			continue
		}
		pad := artW - visibleLen(left)
		out = append(out, "  "+left+strings.Repeat(" ", max(pad, 0))+"    "+r)
	}
	return out
}

func runHome(ctx context.Context) []string {
	st := loadHomeState(ctx)
	items := homeItems(st)
	sel := 0
	restore, err := cbreak(os.Stdin)
	if err != nil {
		fmt.Println(strings.Join(homeLines(st, items, -1, termWidth(os.Stdout)), "\n"))
		return nil
	}
	fmt.Print("\x1b[?25l")
	done := func() { restore(); fmt.Print("\x1b[?25h") }
	lines := homeLines(st, items, sel, termWidth(os.Stdout))
	fmt.Println()
	fmt.Println(strings.Join(lines, "\n"))
	redraw := func() {
		fmt.Printf("\x1b[%dA", len(lines))
		lines = homeLines(st, items, sel, termWidth(os.Stdout))
		for _, l := range lines {
			fmt.Print("\x1b[2K" + l + "\n")
		}
	}
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			done()
			return nil
		}
		moved := false
		for _, k := range splitKeys(buf[:n]) {
			switch k {
			case "\x1b[A", "k":
				sel = (sel - 1 + len(items)) % len(items)
				moved = true
			case "\x1b[B", "j", "\t":
				sel = (sel + 1) % len(items)
				moved = true
			case "\r", "\n":
				done()
				it := items[sel]
				args := it.args
				if it.ask != nil {
					var ok bool
					if args, ok = it.ask(); !ok {
						return nil
					}
				}
				fmt.Println(dim("$ ") + "ss " + strings.Join(args, " "))
				fmt.Println()
				return args
			case "q", "Q", "\x03", "\x04", "\x1b":
				done()
				fmt.Println()
				return nil
			}
		}
		if moved {
			redraw()
		}
	}
}

func splitKeys(b []byte) []string {
	var out []string
	for i := 0; i < len(b); {
		if b[i] == 0x1b && i+2 < len(b) && b[i+1] == '[' {
			out = append(out, string(b[i:i+3]))
			i += 3
			continue
		}
		out = append(out, string(b[i]))
		i++
	}
	return out
}
