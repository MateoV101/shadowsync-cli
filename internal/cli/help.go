package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/config"
)

type helpEntry struct {
	usage, summary string
	details        []string
	examples       []string
}

var helpTopics = map[string]helpEntry{
	"login": {
		usage:   "ss login <server> [<code>] [--api <url>]",
		summary: "Log this machine in. Do it once; every engagement you are on uses the same login.",
		details: []string{
			"<server>      the server's host name or address, e.g. ss.example.com or 10.0.0.2, or a pasted console link (ss knows the ports)",
			"<code>        a one-time device code: web console → Account → Devices → Add device",
			"              (valid for a short time and for this one machine)",
			"              Leave it out to be asked for it without echo, so it stays out of your shell history,",
			"              or set SS_DEVICE_CODE.",
			"--api <url>   the vault API's address, when it isn't the server on port 8443 (also SS_API_URL)",
			"After that the machine renews its own certificate: any command and the background sync renew it at",
			"half-life, and up to 120 days after it expired. Past that, or if the device was removed, ss says it",
			"needs re-linking: run ss login again with a new code.",
			"Running it again with a new code replaces the login.",
		},
		examples: []string{"ss login ss.example.com ssc_...", "ss login 10.0.0.2 ssc_..."},
	},
	"whoami": {
		usage:   "ss whoami [--json]",
		summary: "Show who this machine is logged in as, and your engagements and roles.",
		details: []string{"--json   print it as JSON"},
	},
	"logout": {usage: "ss logout", summary: "Forget this machine's login. Engagement folders stay where they are."},
	"config": {
		usage:   "ss config [--json] [path | vaults-dir <path> | claude|codex|terminal [<setting> <value>...]]",
		summary: "Show or change this machine's settings: where engagement folders go, and how ss claude, ss codex and ss terminal start.",
		details: []string{
			"ss config                                show everything (all three launchers, set or default)",
			"ss config path                           print the settings file's path",
			"ss config --json                         everything as JSON, env values hidden (for scripts and the Obsidian plugin)",
			"ss config claude|codex|terminal --json   one launcher as JSON",
			"ss config vaults-dir <path>              where new engagement folders go (default ~/ShadowSync)",
			"",
			"ss config claude|codex|terminal          show one launcher and how to change it",
			"  claude|codex args <arg>...             arguments always passed first; what you type after",
			"                                         ss claude still wins. No args clears them",
			"  claude|codex bin <path>                run this binary instead of claude/codex on PATH (no path: back to PATH)",
			"  claude|codex env NAME=value            add an environment variable; NAME= removes it (SS_* are set by ss)",
			"  claude|codex env NAME -                the same, reading the value from stdin (keeps it out of ps)",
			"  terminal shell <path>                  the zsh or bash ss terminal records (default $SHELL)",
			"  claude|codex|terminal reset            forget that launcher's settings",
			"",
			"Settings are per machine, in {config} — never in the vault, so no teammate can change",
			"how your agent starts. ss shows env names only, not values. ss claude --dry-run prints the final command.",
		},
		examples: []string{
			"ss config",
			"ss config claude",
			"ss config claude args --model opus",
			"ss config claude args                        # clear them",
			"ss config codex args -m gpt-5 --search",
			"ss config codex bin ~/.local/bin/codex",
			"ss config claude env HTTPS_PROXY=http://127.0.0.1:8080",
			"ss config claude env HTTPS_PROXY=            # remove it",
			"ss config terminal shell /bin/bash",
			"ss config vaults-dir ~/Work/Engagements",
		},
	},
	"open": {
		usage:   "ss open [<engagement>] [--no-launch]",
		summary: "Open an engagement: the first time it creates its folder and syncs it; then it sets up Obsidian and opens it.",
		details: []string{
			"--no-launch   set everything up but don't start Obsidian",
			"Without an engagement, it opens the one whose folder you're in.",
		},
		examples: []string{"ss open acme", "ss open acme --no-launch"},
	},
	"claude": {
		usage:   "ss claude [--vault <folder>] [--no-sync] [--dry-run] [<claude args>...]   ·   ss codex [...]",
		summary: "Start Claude Code or Codex in this engagement, with the shadowsync skill, the ss-team tools (team status, broadcasts, vault notes), and instructions about where it is and where to save its output.",
		details: []string{
			"--vault <folder>   the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"--no-sync          don't start background sync",
			"--dry-run          print what would be launched, without starting it",
			"These options come first. Everything after them goes to the agent, -h and --help included:",
			"ss claude --help is Claude Code's own help; this page is ss help claude. Use -- to end ss's options.",
		},
		examples: []string{"cd ~/ShadowSync/acme && ss claude", "ss codex -m gpt-5"},
	},
	"terminal": {
		usage:    "ss terminal [<engagement>] [--no-sync]   (also: ss shell)",
		summary:  "Open your shell in a recorded terminal: every command run inside the engagement folder is logged with its output for the team.",
		details:  []string{"Without an engagement, it uses the folder you're in. Type exit to leave."},
		examples: []string{"ss terminal acme", "ss terminal"},
	},
	"sync": {
		usage:   "ss sync [--watch | --start | --now | --allow-deletes] [--interval <duration>] [--settle <duration>] [--vault <folder>]",
		summary: "Sync this engagement folder now. Agents, recorded terminals and the Obsidian plugin start background sync for you, so you rarely need this.",
		details: []string{
			"--watch     keep syncing (live updates from the server, local changes every interval)",
			"--start     start background sync (ss sync --watch, logging to .shadowsync/sync.log) unless it is running, and return",
			"            its state is in .shadowsync/status.json, which the Obsidian plugin shows in its status bar",
			"--now       if background sync is running, make it sync at once (also ends a wait to retry); otherwise sync once",
			"--allow-deletes",
			"            let the held-back deletions through: when many files vanish at once (at least 10 and over a quarter of",
			"            the vault, or every file of a top-level folder with 3 or more), sync deletes none of them on the server",
			"            until you run this",
			"--interval  with --watch, how often to look for local changes (default 3s)",
			"--settle    with --watch, upload a changed file only once it has been unchanged this long (default 3s;",
			"            10s for files over 1 MB, 30s over 10 MB; at most 2 minutes for a file that keeps changing; 0 uploads at once)",
			"--vault     the engagement folder (default: the folder you're in)",
		},
		examples: []string{"ss sync", "ss sync --start", "ss sync --now", "ss sync --allow-deletes"},
	},
	"mcp": {
		usage:   "ss mcp [--vault <folder>] [--agent claude|codex]",
		summary: "The ss-team MCP server that ss claude and ss codex give the agent. It speaks MCP over stdin and stdout; you don't run it by hand.",
		details: []string{
			"Tools: team_status, team_inbox, team_broadcast, and the vault tools (vault_search, vault_read, vault_write, ...),",
			"which stay inside the engagement folder. Viewers get the reading tools only, and no team_broadcast.",
			"--vault   the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"--agent   the agent using these tools: claude or codex (its broadcasts say which)",
			"For another MCP client, register ss mcp --vault <folder> as a stdio server.",
		},
	},
	"broadcast": {
		usage:   "ss broadcast [--kind <kind>] [--severity <severity>] [--note <path>] [--agent <agent>] [--vault <folder>] <title> [<body> | -]",
		summary: "Tell everyone on the engagement something short: a finding, useful data, a heads-up. Their agents see it at their next step.",
		details: []string{
			"--kind      finding, data or note (default note)",
			"--severity  info, low, medium, high or critical (default info)",
			"--note      the note in the vault with the details, e.g. facts/findings/sqli-orders.md",
			"--agent     claude or codex, when an agent sends it",
			"--vault     the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"The title is up to 120 characters, the body up to 1000; - reads the body from stdin.",
			"Viewers can read broadcasts but not send them.",
		},
		examples: []string{
			`ss broadcast --kind finding --severity high --note facts/findings/sqli.md "SQLi in /api/orders" "id param, blind, time-based"`,
			`ss broadcast "switching to the mobile app"`,
			`ss broadcast --kind data "hosts in scope" - < scope.txt`,
		},
	},
	"inbox": {
		usage:   "ss inbox [--all] [--json] [--limit <n>] [--vault <folder>]",
		summary: "Show the team broadcasts you haven't seen yet (then they count as seen). Background sync keeps them in .shadowsync/, so this works offline.",
		details: []string{
			"--all     show every broadcast kept here, not only new ones",
			"--json    print them as JSON",
			"--limit   show at most this many, the newest (default 20)",
			"--vault   the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"--hook claude|codex   what agents' hooks run: reads the hook's JSON on stdin, adds new broadcasts",
			"                      to the agent's context, never uses the network and never fails",
			"--wait --hook claude  what Claude Code's background hook runs: waits for a new broadcast, then wakes",
			"                      an idle session so it reads it and updates its notes",
		},
		examples: []string{"ss inbox", "ss inbox --all --limit 100", "ss inbox --json"},
	},
	"status": {
		usage:   "ss status [--json] [--vault <folder>]",
		summary: "Show this folder's local sync state: files and who owns them.",
		details: []string{
			"--json    print it as JSON",
			"--vault   the engagement folder (default: the folder you're in)",
		},
	},
	"vault": {
		usage:   "ss vault check [--json] [--vault <folder>]",
		summary: "Check this engagement's notes and list what needs fixing. Read-only and offline; exits 1 when it finds problems.",
		details: []string{
			"It reports: required frontmatter missing for a note's type; relation properties (evidence, affects, valid_on, ...)",
			"and wikilinks that don't resolve, are ambiguous or point off limits; findings and credentials with no evidence;",
			"host pages that share an ip, or whose name or hostname is in another one's aliases or hostname; conflict copies;",
			"and raw files whose names team_status can't read.",
			"--json    print the report as JSON",
			"--vault   the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"Agents run the same check with the vault_check tool.",
		},
		examples: []string{"ss vault check", "ss vault check --json"},
	},
	"hooks": {
		usage:   "ss hooks status [--agent claude|codex] [--json] [--vault <folder>]",
		summary: "Show whether Claude Code and Codex have approved ShadowSync's hooks, which bring them team broadcasts. Reads local settings only.",
		details: []string{
			"claude   approved once you accept Claude Code's \"trust this folder\" prompt for the engagement folder",
			"codex    approved once you choose \"Trust all and continue\" when Codex asks to review hooks",
			"--vault  the engagement folder (default: $SS_VAULT, then the folder you're in)",
		},
		examples: []string{"ss hooks status", "ss hooks status --agent codex --json"},
	},
	"version": {
		usage:   "ss version [--json] [--offline]",
		summary: "Show this ss, the Obsidian plugin it carries and the one in this vault, and what your server runs and recommends.",
		details: []string{
			"--json     print it as JSON",
			"--offline  don't ask the server",
			"ss --version prints only the version number.",
		},
		examples: []string{"ss version", "ss version --json"},
	},
	"update": {
		usage:   "ss update [--check] [-y, --yes] [--force]",
		summary: "Install the ss and Obsidian plugin versions your server recommends. The server says which release it accepts; ss downloads it from GitHub, checks its SHA-256 and replaces itself.",
		details: []string{
			"--check    only show what would change",
			"-y, --yes  don't ask first. Going back to an older version always asks, in a terminal: --yes doesn't cover it",
			"--force    also replace a symlinked development install",
			"It updates the plugin in every ShadowSync vault that has it and restarts running background sync.",
			"If your server doesn't accept this ss (it's too new or too old), it installs the version the server recommends.",
		},
		examples: []string{"ss update --check", "ss update"},
	},
	"team": {
		usage:   "ss team [status] [<user>] [--since <duration>] [--json] [--vault <folder>]",
		summary: "See who is doing what: each operator's status, recent commands, targets and overlaps (the same as the agents' team_status).",
		details: []string{
			"--since   how far back to look, like 6h or 90m (default 6h)",
			"--json    print the raw team_status JSON",
			"--vault   the engagement folder (default: $SS_VAULT, then the folder you're in)",
			"ss team and ss team <user> are short for ss team status.",
			"Team management (admins): ss team list | create | add | remove | delete (ss help team list)",
		},
		examples: []string{"ss team", "ss team status rita --since 24h"},
	},
	"eng": {
		usage:   "ss eng <subcommand> [<args>]",
		summary: "Engagements and who is on them.",
		details: []string{
			"list [--json]                                  engagements you can see",
			"create <id>                                    create one; you become its owner and its folder is set up",
			"members [--eng <id>] [--json]                  who is on it, directly or through a team",
			"user add <user> [--role <role>] [--eng <id>]   put a user on it; role: operator (default), viewer or owner",
			"user remove <user> [--eng <id>] [--yes]        take them off",
			"team add <team> [--role <role>] [--eng <id>]   give a whole team access: operator (default) or viewer",
			"team remove <team> [--eng <id>] [--yes]        take that access away",
			"archive <id> [--yes]                           admins: freeze and pack it (you type the id to confirm)",
			"restore <id>                                   admins: bring an archived one back",
			"export [<id>] [-o, --output <file>]            admins: download a zip",
			"--eng defaults to the engagement whose folder you're in. Owners manage their own engagements; admins all.",
			"Removing and archiving ask first in a terminal; elsewhere they need -y, --yes.",
		},
		examples: []string{"ss eng create acme", "ss eng user add rita --role viewer", "ss eng team add red --eng acme", "ss eng export acme -o acme.zip"},
	},
	"user": {
		usage:    "ss user create <name> [--admin]",
		summary:  "Create a user (admins). It prints a temporary password; they sign in to the console, choose their own and add their machine (Account → Devices → Add device).",
		examples: []string{"ss user create rita", "ss user create dana --admin"},
	},
	"teams": {
		usage:   "ss team list [--json] | create <team> | add <team> <user>... | remove <team> <user> | delete <team> [--yes]",
		summary: "Teams and their members (admins). Give a team access to an engagement with ss eng team add.",
		details: []string{
			"delete asks first in a terminal; elsewhere it needs -y, --yes.",
		},
		examples: []string{"ss team create red", "ss team add red rita bob", "ss team delete red --yes"},
	},
}

var helpAliases = map[string]string{"codex": "claude", "shell": "terminal"}

func printOverview(w io.Writer) {
	c := func(name, desc string) string {
		return "  " + accent(name) + strings.Repeat(" ", max(1, 26-len(name))) + desc
	}
	lines := []string{
		bold("ShadowSync") + dim(" — shared context for offensive security teams and their AI agents"),
		"",
		bold("Usage") + "  ss <command> [arguments]",
		"",
		bold("Get started"),
		c("login <server> <code>", "log this machine in (code: Account → Devices in the web console)"),
		c("open <engagement>", "set up an engagement's folder and open it in Obsidian"),
		c("whoami", "who you are and your engagements"),
		"",
		bold("Work in an engagement"),
		c("claude, codex", "start an agent here, with the skill and team tools"),
		c("terminal [<engagement>]", "a recorded terminal (also: shell)"),
		c("team [status] [<user>]", "who is doing what"),
		c("broadcast <title> [body]", "tell the team something (a finding, data, a note)"),
		c("inbox", "team broadcasts you haven't seen"),
		c("sync", "sync now (normally automatic)"),
		c("status", "this folder's sync state"),
		c("vault check", "find broken links, missing frontmatter, duplicates"),
		"",
		bold("Manage"),
		c("eng", "create engagements and manage who is on them"),
		c("user create <name>", "create a user (admins)"),
		c("team list|create|add|...", "teams and their members (admins)"),
		"",
		bold("This machine"),
		c("config [claude|codex|...]", "settings: folders, and how claude, codex, terminal start"),
		c("hooks status", "whether Claude Code and Codex approved ShadowSync's hooks"),
		c("version", "versions here and what your server recommends"),
		c("update", "install the versions your server recommends"),
		c("logout", "forget this machine's login"),
		"",
		dim("Run ") + accent("ss help <command>") + dim(" for details and examples."),
		dim("On macOS and Linux, ") + accent("shadowsync") + dim(" is the same command, for when another ss (such as iproute2's) comes first on your PATH."),
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
}

func printHelp(w io.Writer, cmd string) bool {
	_, h, ok := helpTopic(cmd)
	if !ok {
		return false
	}
	fmt.Fprintln(w, bold("Usage")+"  "+h.usage)
	fmt.Fprintln(w)
	fmt.Fprintln(w, h.summary)
	if len(h.details) > 0 {
		fmt.Fprintln(w)
		for _, d := range h.details {
			if d == "" {
				fmt.Fprintln(w)
				continue
			}
			fmt.Fprintln(w, "  "+strings.ReplaceAll(d, "{config}", tildePath(config.Path())))
		}
	}
	if len(h.examples) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, bold("Examples"))
		for _, e := range h.examples {
			fmt.Fprintln(w, "  "+accent(e))
		}
	}
	return true
}

func helpTopic(cmd string) (string, helpEntry, bool) {
	if a, ok := helpAliases[cmd]; ok {
		cmd = a
	}
	h, ok := helpTopics[cmd]
	return cmd, h, ok
}

func usageError(topic, msg string, usage ...string) error {
	var hints []string
	name, h, ok := helpTopic(topic)
	switch {
	case len(usage) > 0:
		for i, u := range usage {
			if i == 0 {
				hints = append(hints, "Usage: "+u)
			} else {
				hints = append(hints, "       "+u)
			}
		}
	case ok:
		hints = append(hints, "Usage: "+h.usage)
	}
	if ok {
		hints = append(hints, "Run ss help "+name+" for details and examples.")
	} else {
		hints = append(hints, "Run ss help to see all commands.")
	}
	return &exitError{code: 2, err: hintErr(msg, hints...)}
}

func extraArgs(topic string, args []string, usage ...string) error {
	return usageError(topic, "unexpected argument "+strconvQuote(args[0]), usage...)
}

func tildePath(p string) string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return p
	}
	if rel, err := filepath.Rel(h, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return p
}
