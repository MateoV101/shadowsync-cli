package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/config"
	"github.com/MateoV101/shadowsync-cli/internal/filelock"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
	"github.com/MateoV101/shadowsync-cli/internal/vaultsync"
)

type Config struct {
	Engagement string `json:"engagement"`
	Operator   string `json:"operator,omitempty"`
}

type Info struct {
	Root, Engagement, Operator string
	Role                       string
}

var ErrNotInVault = errors.New("not inside an engagement folder")

func ConfigPath(root string) string {
	return filepath.Join(root, vaultsync.StateDir, "vault.json")
}

func ReadConfig(root string) (Config, error) {
	var vc Config
	b, err := os.ReadFile(ConfigPath(root))
	if err != nil {
		return vc, err
	}
	return vc, json.Unmarshal(b, &vc)
}

func WriteConfig(root string, vc Config) error {
	if err := os.MkdirAll(filepath.Join(root, vaultsync.StateDir), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(vc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ConfigPath(root), b, 0o644)
}

func RootFrom(dir string) (string, Config, error) {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r
	}
	var found string
	var vc Config
	for d := dir; ; {
		if b, err := os.ReadFile(ConfigPath(d)); err == nil {
			var c Config
			if json.Unmarshal(b, &c) == nil && pathnorm.ValidEngagement(c.Engagement) && (c.Operator == "" || pathnorm.ValidOperator(c.Operator)) {
				found, vc = d, c
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	if found == "" {
		return "", vc, notInVault()
	}
	return found, vc, nil
}

func notInVault() error {
	return &hinted{err: ErrNotInVault, msg: "not inside an engagement folder.",
		hints: []string{"Open one with:  ss open <engagement>   (ss whoami lists yours)"}}
}

func Load(start string, login *config.Profile) (Info, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return Info{}, err
	}
	root, vc, err := RootFrom(dir)
	if err != nil {
		return Info{}, err
	}
	v := Info{Root: root, Engagement: vc.Engagement, Operator: vc.Operator}
	if v.Operator == "" {
		var st vaultsync.State
		if b, err := os.ReadFile(filepath.Join(root, vaultsync.StateDir, "state.json")); err == nil && json.Unmarshal(b, &st) == nil && pathnorm.ValidOperator(st.Operator) {
			v.Operator = st.Operator
		}
	}
	if v.Operator == "" {
		return v, errors.New("vault has no operator yet: run `ss sync` once")
	}
	if login != nil && login.Operator != v.Operator {
		return v, fmt.Errorf("%s belongs to %s, but this machine is logged in as %s", root, v.Operator, login.Operator)
	}
	return v, nil
}

func PathFor(eng string) (string, error) {
	c, err := config.Load()
	if err != nil {
		return "", err
	}
	if p := c.Vaults[eng]; p != "" {
		if vc, err := ReadConfig(p); err == nil && vc.Engagement == eng {
			return p, nil
		}
	}
	d, err := config.VaultsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, eng), nil
}

func Local(eng string) (string, bool) {
	p, err := PathFor(eng)
	if err != nil {
		return "", false
	}
	_, err = ReadConfig(p)
	return p, err == nil
}

func Remember(eng, root string) error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	if c.Vaults[eng] == root {
		return nil
	}
	c.Vaults[eng] = root
	return config.Save(c)
}

func roleFile(root string) string { return filepath.Join(root, vaultsync.StateDir, "role") }

func SavedRole(root string) string {
	b, _ := os.ReadFile(roleFile(root))
	return strings.TrimSpace(string(b))
}

func SaveRole(root, role string) {
	if role != "" && role != SavedRole(root) {
		_ = os.WriteFile(roleFile(root), []byte(role+"\n"), 0o600)
	}
}

func LockPath(root string) string { return filepath.Join(root, vaultsync.StateDir, "sync.lock") }

func SyncRunning(root string) bool {
	f, ok, err := filelock.TryLock(LockPath(root))
	if err != nil {
		return false
	}
	if ok {
		f.Close()
		return false
	}
	return true
}

type hinted struct {
	err   error
	msg   string
	hints []string
}

func (e *hinted) Error() string   { return e.msg }
func (e *hinted) Hints() []string { return e.hints }
func (e *hinted) Unwrap() error   { return e.err }
