package cli

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/MateoV101/shadowsync-cli/internal/config"
)

type command struct {
	name    string
	aliases []string

	agent bool

	ownHelp bool

	session bool
	run     func(ctx context.Context, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{name: "login", run: cmdLogin},
		{name: "open", run: cmdOpen},
		{name: "whoami", run: cmdWhoami},
		{name: "claude", agent: true, ownHelp: true, session: true, run: agentRun("claude")},
		{name: "codex", agent: true, ownHelp: true, session: true, run: agentRun("codex")},
		{name: "terminal", aliases: []string{"shell"}, session: true, run: cmdTerminal},
		{name: "team", run: func(ctx context.Context, args []string) error {
			switch {
			case len(args) > 0 && args[0] == "status":
				return cmdTeamStatus(args[1:])
			case len(args) > 0 && slices.Contains(teamAdmin, args[0]):
				return cmdTeam(ctx, args)
			}
			return cmdTeamStatus(args)
		}},
		{name: "broadcast", run: cmdBroadcast},
		{name: "inbox", run: cmdInbox},
		{name: "hooks", run: cmdHooks},
		{name: "sync", run: cmdSync},
		{name: "status", run: cmdStatus},
		{name: "vault", run: cmdVault},
		{name: "eng", run: cmdEng},
		{name: "user", run: cmdUser},
		{name: "config", run: func(_ context.Context, args []string) error { return cmdConfig(args) }},
		{name: "logout", run: func(_ context.Context, args []string) error {
			if len(args) > 0 {
				return extraArgs("logout", args)
			}
			if err := config.Logout(); err != nil {
				return err
			}
			okf("Logged out. Engagement folders are untouched.")
			return nil
		}},
		{name: "help", aliases: []string{"-h", "--help"}, run: cmdHelp},
		{name: "version", run: cmdVersion},
		{name: "--version", run: func(context.Context, []string) error {
			fmt.Println("ss " + version)
			return nil
		}},
		{name: "update", run: cmdUpdate},

		{name: "mcp", ownHelp: true, run: func(_ context.Context, args []string) error { return cmdMCP(args) }},
		{name: "bridge-dir", run: cmdBridgeDir},
		{name: "hook", ownHelp: true, run: func(context.Context, []string) error {
			if isTerminal(os.Stdin) {
				return usageError("hooks", "ss hook is what installed agent hooks run; it does nothing on its own")
			}
			drainHook()
			return nil
		}},
	}
}

var teamAdmin = []string{"list", "create", "add", "remove", "rm", "delete"}

func cmdHelp(_ context.Context, args []string) error {
	if len(args) == 0 {
		printOverview(os.Stdout)
		return nil
	}
	topic := helpTopicFor(args[0], args[1:])
	if !printHelp(os.Stdout, topic) {
		return usageError("", "no help for "+strconvQuote(args[0]))
	}
	return nil
}

func helpTopicFor(name string, args []string) string {
	if name == "team" && len(args) > 0 && slices.Contains(teamAdmin, args[0]) {
		return "teams"
	}
	return name
}

func wantsHelp(name string, args []string) bool {
	if name == "config" && len(args) >= 2 && (args[1] == "args" || args[1] == "env") {
		args = args[:2]
	}
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" || a == "-help" {
			return true
		}
	}
	return false
}

func agentRun(agent string) func(context.Context, []string) error {
	return func(ctx context.Context, args []string) error { return cmdAgent(ctx, agent, args) }
}

func lookup(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name || slices.Contains(c.aliases, name) {
			return c, true
		}
	}
	return command{}, false
}

func dispatch(ctx context.Context, name string, args []string) error {
	c, ok := lookup(name)
	if !ok {
		return usageError("", "unknown command "+strconvQuote(name))
	}
	if !c.ownHelp && wantsHelp(name, args) {
		if !printHelp(os.Stdout, helpTopicFor(name, args)) {
			printOverview(os.Stdout)
		}
		return nil
	}
	return c.run(ctx, args)
}

func sessionCommand(name string) bool {
	c, ok := lookup(name)
	return ok && c.session
}

func agentBinary(name string) bool {
	c, ok := lookup(name)
	return ok && c.agent && c.name == name
}

func strconvQuote(s string) string { return "\"" + s + "\"" }
