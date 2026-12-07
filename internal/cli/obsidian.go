package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/MateoV101/shadowsync-cli/internal/obsidianplugin"
	"github.com/MateoV101/shadowsync-cli/internal/team"
	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

const (
	rawIgnoreFilter    = `/^operators\/[^\/]+\/collected\/raw\//`
	targetIgnoreFilter = `/^operators\/[^\/]+\/collected\/target-files\//`
	nosyncIgnoreFilter = `/^operators\/[^\/]+\/collected\/not-synced\//`
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func readJSONMap(p string) map[string]any {
	m := map[string]any{}
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func cmdBridgeDir(_ context.Context, args []string) error {
	fs := newFlags("bridge-dir")
	vaultFlag := fs.String("vault", "", "vault root")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	v, err := vaultFromFlag(*vaultFlag)
	if err != nil {
		return err
	}
	dir, err := team.BridgeDir(v.Root)
	if err != nil {
		return err
	}
	fmt.Println(dir)
	return nil
}

func provisionObsidian(v vault.Info) error {
	dir := filepath.Join(v.Root, ".obsidian")
	if err := os.MkdirAll(filepath.Join(dir, "plugins"), 0o755); err != nil {
		return err
	}

	app := readJSONMap(filepath.Join(dir, "app.json"))
	app["alwaysUpdateLinks"] = true
	app["newLinkFormat"] = "absolute"
	app["newFileLocation"] = "folder"
	app["newFileFolderPath"] = "operators/" + v.Operator
	app["attachmentFolderPath"] = "operators/" + v.Operator + "/collected/attachments"
	filters, _ := app["userIgnoreFilters"].([]any)
	app["userIgnoreFilters"] = addUnique(filters, rawIgnoreFilter, targetIgnoreFilter, nosyncIgnoreFilter)
	if err := writeJSON(filepath.Join(dir, "app.json"), app, 0o644); err != nil {
		return err
	}

	if err := obsidianplugin.Install(filepath.Join(dir, "plugins")); err != nil {
		return err
	}
	ssData := filepath.Join(dir, "plugins", obsidianplugin.ID, "data.json")
	sd := readJSONMap(ssData)
	sd["ssPath"] = selfPath()
	if h := os.Getenv("SS_HOME"); h != "" {
		sd["ssHome"] = h
	}
	if err := writeJSON(ssData, sd, 0o600); err != nil {
		return err
	}

	cp := []any{}
	if b, err := os.ReadFile(filepath.Join(dir, "community-plugins.json")); err == nil {
		_ = json.Unmarshal(b, &cp)
	}
	return writeJSON(filepath.Join(dir, "community-plugins.json"), addUnique(cp, obsidianplugin.ID), 0o644)
}

func obsidianAppConfig() string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "obsidian", "obsidian.json")
	case "windows":
		return filepath.Join(os.Getenv("APPDATA"), "obsidian", "obsidian.json")
	default:
		return filepath.Join(firstNonEmpty(os.Getenv("XDG_CONFIG_HOME"), filepath.Join(os.Getenv("HOME"), ".config")), "obsidian", "obsidian.json")
	}
}

func registeredVaults() map[string]string {
	out := map[string]string{}
	var cfg struct {
		Vaults map[string]struct {
			Path string `json:"path"`
		} `json:"vaults"`
	}
	if b, err := os.ReadFile(obsidianAppConfig()); err == nil && json.Unmarshal(b, &cfg) == nil {
		for id, v := range cfg.Vaults {
			out[id] = v.Path
		}
	}
	return out
}

func obsidianRunning(ctx context.Context) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		return exec.CommandContext(context.WithoutCancel(ctx), "pgrep", "-xi", "obsidian").Run() == nil
	}
	return false
}

func quitObsidian(ctx context.Context) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "osascript", "-e", `tell application "Obsidian" to quit`).Run()
	case "linux":
		return exec.CommandContext(ctx, "pkill", "-TERM", "-xi", "obsidian").Run()
	}
	return errors.New("not supported on this system")
}

func registerVault(ctx context.Context, root string) (string, error) {
	for id, p := range registeredVaults() {
		if filepath.Clean(p) == filepath.Clean(root) {
			return id, nil
		}
	}
	if obsidianRunning(ctx) {
		return "", errors.New("obsidian is running")
	}
	cfgPath := obsidianAppConfig()
	cfg := readJSONMap(cfgPath)
	vaults, _ := cfg["vaults"].(map[string]any)
	if vaults == nil {
		vaults = map[string]any{}
	}
	id := randomHex(8)
	vaults[id] = map[string]any{"path": root, "ts": time.Now().UnixMilli()}
	cfg["vaults"] = vaults
	if b, err := os.ReadFile(cfgPath); err == nil {
		_ = os.WriteFile(cfgPath+".bak-ss", b, 0o600)
	}
	return id, writeJSON(cfgPath, cfg, 0o600)
}

func openURI(ctx context.Context, u string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "open", u).Run()
	case "windows":
		return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", u).Run()
	default:
		return exec.CommandContext(ctx, "xdg-open", u).Run()
	}
}
