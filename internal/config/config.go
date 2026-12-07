package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/filelock"
)

func Home() string {
	if h := os.Getenv("SS_HOME"); h != "" {
		return h
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(d, "shadowsync")
}

func Path() string { return filepath.Join(Home(), "config.json") }

const Version = 1

type Config struct {
	Version   int                       `json:"version,omitempty"`
	VaultsDir string                    `json:"vaults_dir,omitempty"`
	Vaults    map[string]string         `json:"vaults,omitempty"`
	Agents    map[string]LaunchDefaults `json:"agents"`
}

var Launchers = []string{"claude", "codex", "terminal"}

func (c *Config) withDefaults() {
	if c.Agents == nil {
		c.Agents = map[string]LaunchDefaults{}
	}
	for _, n := range Launchers {
		d := c.Agents[n]
		if d.Args == nil {
			d.Args = []string{}
		}
		if d.Env == nil {
			d.Env = map[string]string{}
		}
		c.Agents[n] = d
	}
}

type LaunchDefaults struct {
	Bin   string            `json:"bin"`
	Args  []string          `json:"args"`
	Env   map[string]string `json:"env"`
	Shell string            `json:"shell"`
}

func Load() (Config, error) {
	var c Config
	b, err := os.ReadFile(Path())
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return c, err
	default:
		if err := json.Unmarshal(b, &c); err != nil {
			return Config{Vaults: map[string]string{}}, &Error{
				msg:   fmt.Sprintf("%s is damaged: %v", Path(), err),
				hints: []string{"Fix it by hand, or move it away to start over (ss forgets where engagement folders are; ss open finds them again)."},
				err:   err,
			}
		}
		if c.Version > Version {
			return c, fmt.Errorf("%s was written by a newer ss (format %d): upgrade ss", Path(), c.Version)
		}
	}
	if c.Vaults == nil {
		c.Vaults = map[string]string{}
	}
	c.withDefaults()
	return c, nil
}

func Seed() error {
	if _, err := os.Stat(Path()); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	c, err := Load()
	if err != nil {
		return err
	}
	return Save(c)
}

func Save(c Config) error {
	c.Version = Version
	c.withDefaults()
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return filelock.WriteFile(Path(), b, 0o600)
}

func Launch(name string) (LaunchDefaults, error) {
	c, err := Load()
	return c.Agents[name], err
}

func VaultsDir() (string, error) {
	if d := firstEnv("SS_VAULTS_DIR", "SS_VAULTS"); d != "" {
		return d, nil
	}
	c, err := Load()
	if err != nil {
		return "", err
	}
	if c.VaultsDir != "" {
		return c.VaultsDir, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		h = os.Getenv("HOME")
	}
	return filepath.Join(h, "ShadowSync"), nil
}

func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

type Error struct {
	msg   string
	hints []string
	err   error
}

func (e *Error) Error() string { return e.msg }

func (e *Error) Hints() []string { return e.hints }

func (e *Error) Unwrap() error { return e.err }

func firstEnv(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}
