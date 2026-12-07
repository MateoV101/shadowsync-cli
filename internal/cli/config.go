package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/config"
)

var launchers = config.Launchers

func cmdConfig(args []string) error {
	head, tail := args, []string(nil)
	if len(args) >= 2 && (slices.Contains(launchers, args[0]) || args[0] == "shell") {
		head, tail = args[:2], args[2:]
	}
	fs := newFlags("config")
	asJSON := fs.Bool("json", false, "")
	if err := parseArgs(fs, head); err != nil {
		return err
	}
	args = append(fs.Args(), tail...)
	if *asJSON {
		switch {
		case len(args) == 0:
			return printConfigJSON("")
		case len(args) == 1 && (slices.Contains(launchers, args[0]) || args[0] == "shell"):
			return printConfigJSON(args[0])
		}
		return usageError("config", "--json shows settings; it can't be combined with changing them")
	}
	switch {
	case len(args) == 0:
		if err := config.Seed(); err != nil {
			return err
		}
		c, err := config.Load()
		if err != nil {
			return err
		}
		dir, err := config.VaultsDir()
		if err != nil {
			return err
		}
		kv(os.Stdout,
			[2]string{"settings", config.Path()},
			[2]string{"login", filepath.Join(config.Home(), "profile.json")},
			[2]string{"new folders", dir})
		if len(c.Vaults) > 0 {
			fmt.Println()
			var rows [][]string
			names := make([]string, 0, len(c.Vaults))
			for e := range c.Vaults {
				names = append(names, e)
			}
			sort.Strings(names)
			for _, e := range names {
				rows = append(rows, []string{e, c.Vaults[e]})
			}
			table(os.Stdout, []string{"Engagement", "Folder on this machine"}, rows)
		}
		printLaunchDefaults(c)
		fmt.Println()
		fmt.Println(dim("Show or change one: ") + accent("ss config claude") + dim(" · every setting: ") + accent("ss help config"))
		return nil
	case len(args) == 1 && args[0] == "path":
		fmt.Println(config.Path())
		return nil
	case len(args) == 2 && args[0] == "vaults-dir":
		d, err := filepath.Abs(config.ExpandHome(args[1]))
		if err != nil {
			return err
		}
		c, err := config.Load()
		if err != nil {
			return err
		}
		c.VaultsDir = d
		if err := config.Save(c); err != nil {
			return err
		}
		okf("New engagement folders go to %s %s", d, dim("(existing ones stay where they are)"))
		return nil
	case len(args) == 1 && (slices.Contains(launchers, args[0]) || args[0] == "shell"):
		return showLauncher(args[0])
	case len(args) >= 2 && (slices.Contains(launchers, args[0]) || args[0] == "shell"):
		return setLaunchDefault(args[0], args[1], args[2:])
	}
	return configUsageErr(args)
}

func configUsageErr(args []string) error {
	msg := "unknown setting " + strconvQuote(args[0])
	if len(args) > 0 && (slices.Contains(launchers, args[0]) || args[0] == "shell" || args[0] == "path" || args[0] == "vaults-dir") {
		msg = "wrong arguments for ss config " + args[0]
	}
	return usageError("config", msg)
}

func showLauncher(name string) error {
	if name == "shell" {
		name = "terminal"
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	d := c.Agents[name]
	var pairs [][2]string
	if name == "terminal" {
		pairs = append(pairs, [2]string{"shell", firstNonEmpty(d.Shell, dim("$SHELL (default)"))})
	} else {
		env := sortedKeys(d.Env)
		pairs = append(pairs,
			[2]string{"binary", firstNonEmpty(d.Bin, dim(name+" on PATH (default)"))},
			[2]string{"args", firstNonEmpty(strings.Join(d.Args, " "), dim("none"))},
			[2]string{"env", firstNonEmpty(strings.Join(env, ", "), dim("none"))})
	}
	fmt.Println(bold("ss " + name))
	kv(os.Stdout, pairs...)
	fmt.Println()
	if name == "terminal" {
		fmt.Println(dim("Change: ") + accent("ss config terminal shell /bin/bash") + dim(" · back to defaults: ") + accent("ss config terminal reset"))
	} else {
		fmt.Println(dim("Change: ") + accent("ss config "+name+" args ...") + dim(", ") + accent("bin <path>") + dim(", ") + accent("env NAME=value") + dim(" · back to defaults: ") + accent("ss config "+name+" reset"))
		fmt.Println(dim("Check the result: ") + accent("ss "+name+" --dry-run"))
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func setLaunchDefault(name, key string, vals []string) error {
	if name == "shell" {
		name = "terminal"
	}
	c, err := config.Load()
	if err != nil {
		return err
	}
	if c.Agents == nil {
		c.Agents = map[string]config.LaunchDefaults{}
	}
	d := c.Agents[name]
	agent := name != "terminal"
	switch {
	case key == "reset" && len(vals) == 0:
		d = config.LaunchDefaults{}
	case key == "args" && agent:
		d.Args = append([]string(nil), vals...)
	case key == "bin" && agent && len(vals) <= 1:
		d.Bin = ""
		if len(vals) == 1 {
			d.Bin = config.ExpandHome(vals[0])
		}
	case key == "env" && agent && (len(vals) == 1 && strings.Contains(vals[0], "=") || len(vals) == 2 && vals[1] == "-" && !strings.Contains(vals[0], "=")):
		k, v, _ := strings.Cut(vals[0], "=")
		if len(vals) == 2 {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
			if err != nil {
				return err
			}
			v = strings.TrimRight(string(b), "\r\n")
		}
		if k == "" || strings.HasPrefix(k, "SS_") {
			return usageError("config", "env: give NAME=value (SS_* variables are set by ss)")
		}
		if d.Env == nil {
			d.Env = map[string]string{}
		}
		if v == "" {
			delete(d.Env, k)
		} else {
			d.Env[k] = v
		}
	case key == "shell" && !agent && len(vals) <= 1:
		d.Shell = ""
		if len(vals) == 1 {
			sh := config.ExpandHome(vals[0])
			if b := filepath.Base(sh); b != "zsh" && b != "bash" {
				return usageError("config", "shell: ss terminal records zsh or bash")
			}
			d.Shell = sh
		}
	default:
		return configUsageErr([]string{name, key})
	}
	c.Agents[name] = d
	if err := config.Save(c); err != nil {
		return err
	}
	okf("Saved %s defaults %s", name, dim("("+config.Path()+")"))
	printLaunchDefaults(c)
	return nil
}

func printLaunchDefaults(c config.Config) {
	var rows [][]string
	for _, name := range launchers {
		d := c.Agents[name]
		bin := firstNonEmpty(d.Bin, d.Shell)
		if bin == "" && name == "terminal" {
			bin = dim("$SHELL")
		}
		rows = append(rows, []string{name, firstNonEmpty(bin, dim("default")), firstNonEmpty(strings.Join(d.Args, " "), dim("—")), firstNonEmpty(strings.Join(sortedKeys(d.Env), ", "), dim("—"))})
	}
	fmt.Println()
	table(os.Stdout, []string{"Launch", "Binary / shell", "Default args", "Env"}, rows)
}

func printConfigJSON(launcher string) error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	dir, err := config.VaultsDir()
	if err != nil {
		return err
	}
	agents := map[string]config.LaunchDefaults{}
	for name, d := range c.Agents {
		env := map[string]string{}
		for k := range d.Env {
			env[k] = "•••"
		}
		d.Env = env
		agents[name] = d
	}
	if launcher != "" {
		if launcher == "shell" {
			launcher = "terminal"
		}
		return printJSON(agents[launcher])
	}
	b, err := json.MarshalIndent(map[string]any{
		"settings":   config.Path(),
		"vaults_dir": dir,
		"vaults":     c.Vaults,
		"agents":     agents,
	}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
