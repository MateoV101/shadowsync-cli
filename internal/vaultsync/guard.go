package vaultsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

const (
	DeleteBreakerMin    = 10
	DeleteBreakerFolder = 3

	heldFile  = "held-deletes.json"
	allowFile = "allow-deletes"
)

type Held struct {
	Deletes int      `json:"deletes"`
	Tracked int      `json:"tracked"`
	Folder  string   `json:"folder,omitempty"`
	ID      string   `json:"id"`
	Keys    []string `json:"keys,omitempty"`
}

func (s *Syncer) Held() Held {
	h := s.held
	h.Keys = nil
	return h
}

func (s *Syncer) pushRenames(ctx context.Context, keys, gone []string) (map[string]bool, []string, error) {
	if len(gone) == 0 {
		return nil, gone, nil
	}
	goneBy := map[string][]string{}
	for _, g := range gone {
		f := pathnorm.Fold(g)
		goneBy[f] = append(goneBy[f], g)
	}
	newBy := map[string][]string{}
	for _, k := range keys {
		if s.st.Files[k] != nil {
			continue
		}
		if f := pathnorm.Fold(k); len(goneBy[f]) > 0 {
			newBy[f] = append(newBy[f], k)
		}
	}
	type pair struct{ from, to string }
	var pairs []pair
	for f, to := range newBy {
		if len(to) == 1 && len(goneBy[f]) == 1 {
			pairs = append(pairs, pair{goneBy[f][0], to[0]})
		}
	}
	if len(pairs) == 0 {
		return nil, gone, nil
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].from < pairs[j].from })
	var froms, tos []string
	for _, p := range pairs {
		froms, tos = append(froms, p.from), append(tos, p.to)
	}
	s.prefetch("delete", froms)
	s.prefetch("write", tos)
	skip, handled := map[string]bool{}, map[string]bool{}
	for _, p := range pairs {
		e := s.st.Files[p.from]
		if e.ETag == "" || pathnorm.Ignored(p.from) {
			delete(s.st.Files, p.from)
			handled[p.from] = true
			continue
		}
		if !s.allowed("delete", p.from) || !s.allowed("write", p.to) {
			continue
		}
		err := s.Remote.Delete(ctx, s.st.Engagement, p.from, e.ETag)
		switch client.StatusOf(err) {
		case 0:
			if err != nil {
				return nil, nil, err
			}
			fallthrough
		case 404:
			delete(s.st.Files, p.from)
			handled[p.from] = true
			if s.st.Renamed == nil {
				s.st.Renamed = map[string]bool{}
			}
			s.st.Renamed[p.to] = true
			s.Log("renamed %s to %s", p.from, p.to)
		default:
			skip[p.to], handled[p.from] = true, true
			s.Log("can't rename %s to %s on the server yet (%v); both are left as they are until the next sync", p.from, p.to, err)
		}
	}
	rest := make([]string, 0, len(gone))
	for _, g := range gone {
		if !handled[g] {
			rest = append(rest, g)
		}
	}
	return skip, rest, nil
}

func (s *Syncer) whyUnknown(key string) string {
	for d := path.Dir(key); d != "." && d != "/"; d = path.Dir(d) {
		if why, ok := s.blind[d]; ok {
			return d + " is " + why
		}
	}
	if dir, why := s.blockedParent(key); dir != "" {
		return dir + " is " + why
	}
	fi, err := s.root.Lstat(rel(key))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil:
		return key + " can't be read"
	case linkLike(fi.Mode()):
		return key + " is a symlink or junction"
	case fi.IsDir():
		return ""
	}
	return key + " is still on disk under another name or case"
}

func (s *Syncer) dropUnknown(gone []string) []string {
	out := make([]string, 0, len(gone))
	count := map[string]int{}
	for _, key := range gone {
		if why := s.whyUnknown(key); why != "" {
			count[why]++
			continue
		}
		out = append(out, key)
	}
	seen := make(map[string]bool, len(count))
	reasons := make([]string, 0, len(count))
	for why := range count {
		reasons = append(reasons, why)
	}
	sort.Strings(reasons)
	for _, why := range reasons {
		seen[why] = true
		if !s.unknown[why] {
			s.Log("%s: not deleting the %d tracked file(s) behind it on the server; they are left alone until it is a normal folder or file again", why, count[why])
		}
	}
	s.unknown = seen
	return out
}

func topFolder(key string) string {
	if i := strings.IndexByte(key, '/'); i > 0 {
		return key[:i]
	}
	return ""
}

func heldID(keys []string) string {
	h := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(h[:16])
}

func (s *Syncer) takeApproval() (string, bool) {
	name := stateRel(allowFile)
	b, err := s.root.ReadFile(name)
	if err != nil {
		return "", false
	}
	_ = s.root.Remove(name)
	return strings.TrimSpace(string(b)), true
}

func (s *Syncer) clearHeld() {
	if s.held.ID != "" {
		s.Log("no deletions are on hold any more")
	}
	s.held = Held{}
	_ = s.root.Remove(stateRel(heldFile))
}

func (s *Syncer) breaker(gone []string) []string {
	approval, asked := s.takeApproval()
	s.prefetch("delete", gone)
	var del []string
	for _, k := range gone {
		if e := s.st.Files[k]; e.ETag != "" && !pathnorm.Ignored(k) && s.allowed("delete", k) {
			del = append(del, k)
		}
	}
	tracked, perTop := 0, map[string]int{}
	for k, e := range s.st.Files {
		if e.ETag == "" {
			continue
		}
		tracked++
		if top := topFolder(k); top != "" {
			perTop[top]++
		}
	}
	delTop := map[string]int{}
	for _, k := range del {
		if top := topFolder(k); top != "" {
			delTop[top]++
		}
	}
	folder := ""
	for top, n := range delTop {
		if n >= DeleteBreakerFolder && n == perTop[top] && (folder == "" || top < folder) {
			folder = top
		}
	}
	if !((len(del) >= DeleteBreakerMin && 4*len(del) > tracked) || folder != "") {
		s.clearHeld()
		return gone
	}
	h := Held{Deletes: len(del), Tracked: tracked, Folder: folder, ID: heldID(del), Keys: del}
	if asked && approval == h.ID {
		s.Log("deleting %d file(s) on the server, as approved with ss sync --allow-deletes", len(del))
		s.clearHeld()
		return gone
	}
	if asked {
		s.Log("the deletions on hold changed after ss sync --allow-deletes was run; run it again to approve these %d", len(del))
	}
	hold := make(map[string]bool, len(del))
	for _, k := range del {
		hold[k] = true
	}
	out := make([]string, 0, len(gone)-len(del))
	for _, k := range gone {
		if !hold[k] {
			out = append(out, k)
		}
	}
	if h.ID != s.held.ID {
		where := ""
		if folder != "" {
			where = ", all of " + folder + "/"
		}
		s.Log("holding back %d deletion(s) (%d of %d tracked files%s): that many files vanishing at once usually means a moved, renamed or unmounted folder, not deliberate deletes. Nothing was deleted on the server. If you meant it, run `ss sync --allow-deletes` in the vault; otherwise put the files back",
			len(del), len(del), tracked, where)
		if b, err := json.MarshalIndent(h, "", " "); err == nil {
			if err := s.writeState(stateRel(heldFile), b, true); err != nil {
				s.Log("can't record the held deletions: %v", err)
			}
		}
	}
	s.held = h
	return out
}

func readHeld(root string) (*os.Root, Held, error) {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, Held{}, err
	}
	b, err := r.ReadFile(stateRel(heldFile))
	if errors.Is(err, fs.ErrNotExist) {
		return r, Held{}, nil
	}
	var h Held
	if err == nil {
		err = json.Unmarshal(b, &h)
	}
	if err == nil && h.ID == "" {
		err = errors.New("it has no id")
	}
	if err != nil {
		_ = r.Close()
		return nil, Held{}, fmt.Errorf("can't read the held deletions in %s: %w", filepath.Join(root, stateRel(heldFile)), err)
	}
	return r, h, nil
}

func HeldDeletes(root string) Held {
	r, h, err := readHeld(root)
	if err != nil {
		return Held{}
	}
	_ = r.Close()
	h.Keys = nil
	return h
}

func ApproveHeldDeletes(root string) (Held, error) {
	r, h, err := readHeld(root)
	if err != nil {
		return Held{}, err
	}
	defer r.Close()
	if h.ID == "" {
		return Held{}, nil
	}
	if err := r.WriteFile(stateRel(allowFile), []byte(h.ID+"\n"), 0o600); err != nil {
		return Held{}, err
	}
	h.Keys = nil
	return h, nil
}

func (s *Syncer) caseInsensitive() bool {
	if s.caseless == nil {
		_, err := s.root.Lstat(strings.ToUpper(StateDir))
		v := err == nil
		s.caseless = &v
	}
	return *s.caseless
}

func (s *Syncer) onDiskName(key string) (string, bool) {
	dir, base := path.Dir(key), path.Base(key)
	ents, err := fs.ReadDir(s.root.FS(), dir)
	if err != nil {
		return "", false
	}
	fold, other := pathnorm.Fold(base), ""
	for _, e := range ents {
		if e.Name() == base {
			return key, true
		}
		if c, err := pathnorm.Clean(e.Name()); err == nil && c == base {
			return key, true
		}
		if other == "" && pathnorm.Fold(e.Name()) == fold {
			other = e.Name()
		}
	}
	if other == "" {
		return "", false
	}
	return path.Join(dir, other), true
}

func (s *Syncer) caseTwinOnDisk(key string) bool {
	if !s.caseInsensitive() {
		return false
	}
	if _, err := s.root.Lstat(rel(key)); err != nil {
		return false
	}
	name, ok := s.onDiskName(key)
	return ok && name != key
}

func (s *Syncer) dropCaseTwin(key string) {
	if s.st.Files[key] != nil || !s.caseTwinOnDisk(key) {
		return
	}
	if name, ok := s.onDiskName(key); ok && name != key {
		_ = s.root.Rename(rel(name), rel(key))
	}
}
