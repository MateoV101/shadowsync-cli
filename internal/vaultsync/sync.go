package vaultsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/pathnorm"
)

const StateDir = ".shadowsync"

type Entry struct {
	ETag  string `json:"etag"`
	Owner string `json:"owner"`

	MTime int64 `json:"mtime"`
	Size  int64 `json:"size"`

	SkippedHash  string `json:"skipped_hash,omitempty"`
	SkippedMTime int64  `json:"skipped_mtime,omitempty"`
	SkippedSize  int64  `json:"skipped_size,omitempty"`
}

type State struct {
	Engagement string            `json:"engagement"`
	Operator   string            `json:"operator"`
	Cursor     int64             `json:"cursor"`
	Files      map[string]*Entry `json:"files"`

	Blocked map[string]bool `json:"blocked,omitempty"`
	Renamed map[string]bool `json:"renamed,omitempty"`
}

type Remote interface {
	Put(ctx context.Context, eng, p string, data []byte, o client.PutOptions) (client.PutResult, error)
	Get(ctx context.Context, eng, p string) (client.File, error)
	Delete(ctx context.Context, eng, p, ifMatch string) error
	Changes(ctx context.Context, eng string, since int64, limit int) (client.ChangesPage, error)
	Snapshot(ctx context.Context, eng string) (client.Snapshot, error)
	Versions(ctx context.Context, eng string, paths []string) (map[string][]string, error)
	Access(ctx context.Context, eng string, checks []client.AccessCheck) ([]client.Access, error)
	Me(ctx context.Context) (client.Me, error)
}

type Syncer struct {
	Root   string
	Remote Remote
	Device string

	Versions *client.VersionsBrief

	Log func(format string, a ...any)
	Now func() time.Time

	Settle time.Duration

	MaxWait time.Duration

	AfterRead func(key string)

	Progress func(phase string, done, total int)

	Secrets func() [][]byte

	secrets [][]byte

	root *os.Root

	st            *State
	role          string
	access        map[string]bool
	serverIgnored map[string]bool
	accessCtx     context.Context
	backfilled    bool
	notice        string

	past map[string]map[string]bool

	pending map[string]time.Time

	blind    map[string]string
	unknown  map[string]bool
	said     map[string]bool
	saying   map[string]bool
	saved    []byte
	refused  map[string]bool
	held     Held
	caseless *bool
}

type progress struct {
	s           *Syncer
	rep         *Report
	phase       string
	done, total int
	base        Report
	shown       bool
}

func (s *Syncer) track(phase string, total int, rep *Report) *progress {
	return &progress{s: s, rep: rep, phase: phase, total: total, base: *rep}
}

func (p *progress) tick() {
	p.done++
	if !p.shown {
		now, base := *p.rep, p.base
		now.Waiting, base.Waiting = 0, 0
		p.shown = now != base
	}
	if p.shown && p.s.Progress != nil {
		p.s.Progress(p.phase, min(p.done, p.total), p.total)
	}
}

func (p *progress) end() {
	if p.shown && p.done < p.total && p.s.Progress != nil {
		p.s.Progress(p.phase, p.total, p.total)
	}
}

type Report struct {
	Pulled, Pushed, Deleted, Merged, Conflicts, Reverted, Skipped int

	Waiting int
}

func (r Report) String() string {
	return fmt.Sprintf("pulled %d, pushed %d, deleted %d, merged %d, conflicts %d, reverted %d, skipped %d",
		r.Pulled, r.Pushed, r.Deleted, r.Merged, r.Conflicts, r.Reverted, r.Skipped)
}

func (r Report) Changed() bool {
	r.Waiting = 0
	return r != (Report{})
}

func Open(root, eng, operator string, remote Remote, device string) (*Syncer, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, err
	}
	s := &Syncer{Root: abs, Remote: remote, Device: device, Log: func(string, ...any) {}, Now: time.Now}
	if err := s.openRoot(); err != nil {
		return nil, err
	}
	if err := s.root.MkdirAll(stateRel("tmp"), 0o700); err != nil {
		_ = s.Close()
		return nil, err
	}
	st, notice, err := s.loadState(eng, operator)
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	s.st, s.notice = st, notice
	return s, nil
}

var stateFile = stateRel("state.json")

func (s *Syncer) loadState(eng, operator string) (*State, string, error) {
	read := func(p string) (*State, []byte, error) {
		b, err := s.root.ReadFile(p)
		if err != nil {
			return nil, nil, err
		}
		var st State
		if err := json.Unmarshal(b, &st); err != nil {
			return nil, nil, fmt.Errorf("corrupt sync state: %w", err)
		}
		return &st, b, nil
	}
	main, saved, mainErr := read(stateFile)
	var notice string
	if mainErr != nil {
		problem := "missing"
		if !errors.Is(mainErr, os.ErrNotExist) {
			problem = "corrupt"
		}
		if bak, _, err := read(stateFile + ".bak"); err == nil {
			main, notice = bak, "sync state was "+problem+"; recovered it from the backup"
		} else {
			if problem == "corrupt" {
				aside := stateFile + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
				_ = s.root.Rename(stateFile, aside)
				notice = "sync state was corrupt (kept as " + filepath.Base(aside) + ") and had no backup; "
			} else if _, err := s.root.Stat(stateFile + ".bak"); err == nil || s.hasFiles() {
				notice = "sync state was missing; "
			}
			if notice != "" {
				notice += "re-syncing: copies the server already had are matched against its history, local edits are kept"
			}
			main = &State{Engagement: eng, Operator: operator, Cursor: -1}
		}
	}
	if main.Engagement != eng || main.Operator != operator {
		return nil, "", fmt.Errorf("vault belongs to %s/%s, not %s/%s", main.Operator, main.Engagement, operator, eng)
	}
	if main.Files == nil {
		main.Files = map[string]*Entry{}
	}
	s.saved = saved
	return main, notice, nil
}

func (s *Syncer) hasFiles() bool {
	ents, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return false
	}
	for _, e := range ents {
		if e.Name() != StateDir {
			return true
		}
	}
	return false
}

func (s *Syncer) saveState() error {
	b, _ := json.MarshalIndent(s.st, "", " ")
	if bytes.Equal(b, s.saved) {
		return nil
	}
	prev := s.saved
	if prev == nil {
		prev = b
	}
	if err := s.writeState(stateFile+".bak", prev, false); err != nil {
		return err
	}
	if err := s.writeState(stateFile, b, true); err != nil {
		return err
	}
	s.saved = b
	return nil
}

func (s *Syncer) allowed(op, key string) bool {
	if s.role == "viewer" {
		return false
	}
	k := op + "\x00" + key
	if v, ok := s.access[k]; ok {
		return v
	}
	s.prefetch(op, []string{key})
	if v, ok := s.access[k]; ok {
		return v
	}
	return true
}

func (s *Syncer) prefetch(op string, keys []string) {
	if s.role == "viewer" || s.accessCtx == nil {
		return
	}
	var checks []client.AccessCheck
	for _, key := range keys {
		if _, ok := s.access[op+"\x00"+key]; !ok {
			checks = append(checks, client.AccessCheck{Path: key, Op: op})
		}
	}
	if len(checks) == 0 {
		return
	}
	res, err := s.Remote.Access(s.accessCtx, s.st.Engagement, checks)
	if err != nil || len(res) != len(checks) {
		return
	}
	for i, c := range checks {
		s.access[op+"\x00"+c.Path] = res[i].Allow
		if res[i].Ignored {
			if s.serverIgnored == nil {
				s.serverIgnored = map[string]bool{}
			}
			if !s.serverIgnored[c.Path] {
				s.Log("leaving %s alone: the server never syncs it", c.Path)
			}
			s.serverIgnored[c.Path] = true
		}
	}
}

func (s *Syncer) Role() string { return s.role }

func (s *Syncer) writable(key string) bool { return s.allowed("write", key) }

func (s *Syncer) Cycle(ctx context.Context) (Report, error) {
	var rep Report
	if err := s.openRoot(); err != nil {
		return rep, err
	}
	me, err := s.Remote.Me(ctx)
	if err != nil {
		return rep, err
	}
	s.Versions = me.Versions
	s.role = ""
	for _, m := range me.Memberships {
		if m.Engagement == s.st.Engagement {
			s.role = m.Role
		}
	}
	s.access, s.accessCtx = map[string]bool{}, ctx
	defer func() { s.accessCtx = nil }()
	if s.Secrets != nil {
		s.secrets = s.Secrets()
	}
	if s.role == "" {
		return rep, fmt.Errorf("%s is not a member of engagement %q", me.Operator, s.st.Engagement)
	}
	if s.notice != "" {
		s.Log("%s", s.notice)
		s.notice = ""
	}
	s.saying = map[string]bool{}
	defer func() { s.past = nil }()
	if !s.backfilled {
		for key, e := range s.st.Files {
			s.backfillBase(key, e)
		}
		s.pruneBases()
		s.backfilled = true
	}
	if err := s.pull(ctx, &rep); err != nil {
		_ = s.saveState()
		return rep, err
	}
	if err := s.push(ctx, &rep); err != nil {
		_ = s.saveState()
		return rep, err
	}
	if rep.Changed() {
		s.pruneBases()
	}
	return rep, s.saveState()
}

func (s *Syncer) hashFile(key string) (string, error) {
	f, err := s.root.Open(rel(key))
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type localInfo struct {
	exists bool
	hash   string
	mtime  int64
	size   int64
}

func (s *Syncer) stat(key string) (localInfo, error) {
	fi, err := s.root.Lstat(rel(key))
	if errors.Is(err, os.ErrNotExist) {
		return localInfo{}, nil
	}
	if err != nil {
		return localInfo{}, err
	}
	if !fi.Mode().IsRegular() {
		return localInfo{}, nil
	}
	li := localInfo{exists: true, mtime: fi.ModTime().UnixNano(), size: fi.Size()}
	if e := s.st.Files[key]; e != nil && e.MTime == li.mtime && e.Size == li.size {
		li.hash = e.ETag
		return li, nil
	}
	if e := s.st.Files[key]; e != nil && e.SkippedHash != "" && e.SkippedMTime == li.mtime && e.SkippedSize == li.size {
		li.hash = e.SkippedHash
		return li, nil
	}
	li.hash, err = s.hashFile(key)
	return li, err
}

func (s *Syncer) dirty(key string, li localInfo) bool {
	e := s.st.Files[key]
	if e == nil {
		return li.exists
	}
	return !li.exists || li.hash != e.ETag
}

func (s *Syncer) inTheWay(key string) error {
	if err := s.checkNoSymlinkParents(key); err != nil {
		return err
	}
	if fi, err := s.root.Lstat(rel(key)); err == nil && !fi.Mode().IsRegular() {
		return &blockedError{key + " exists locally and is not a regular file (a folder or symlink is in the way)"}
	}
	return nil
}

func (s *Syncer) writeLocal(key string, data []byte, readOnly bool) (localInfo, error) {
	dst := rel(key)
	if err := s.inTheWay(key); err != nil {
		return localInfo{}, err
	}
	if err := s.root.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		if berr := s.inTheWay(key); berr != nil {
			return localInfo{}, berr
		}
		return localInfo{}, err
	}
	tmp, f, err := s.createTemp("dl-")
	if err != nil {
		return localInfo{}, err
	}
	defer func() { _ = s.root.Remove(tmp) }()
	mode := os.FileMode(0o644)
	if readOnly {
		mode = 0o444
	}
	_, werr := f.Write(data)
	merr := f.Chmod(mode)
	cerr := f.Close()
	if err := errors.Join(werr, merr, cerr); err != nil {
		return localInfo{}, err
	}
	if err := s.inTheWay(key); err != nil {
		return localInfo{}, err
	}
	s.dropCaseTwin(key)
	if err := s.root.Rename(tmp, dst); err != nil {
		if berr := s.inTheWay(key); berr != nil {
			return localInfo{}, berr
		}
		return localInfo{}, err
	}
	fi, err := s.root.Lstat(dst)
	if err != nil {
		return localInfo{}, err
	}
	sum := sha256.Sum256(data)
	return localInfo{exists: true, hash: hex.EncodeToString(sum[:]), mtime: fi.ModTime().UnixNano(), size: fi.Size()}, nil
}

func (s *Syncer) stamp() string { return s.Now().UTC().Format("20060102-150405") }

func (s *Syncer) conflictName(key string) string {
	ext := path.Ext(key)
	dev := s.Device
	if len(dev) > 8 {
		dev = dev[:8]
	}
	suffix := ".conflict-" + dev + "-" + s.stamp()
	if len(ext) > pathnorm.MaxSegmentLen/2 {
		ext = ""
	}
	stem := strings.TrimSuffix(key, ext)
	if over := len(path.Base(stem)) + len(suffix) + len(ext) - pathnorm.MaxSegmentLen; over > 0 {
		cut := len(stem) - over
		for !utf8.RuneStart(stem[cut]) {
			cut--
		}
		stem = stem[:cut]
	}
	return stem + suffix + ext
}

func (s *Syncer) quarantine(key, why string) error {
	if err := s.checkNoSymlinkParents(key); err != nil {
		return err
	}
	dst := stateRel("rejected", s.stamp(), rel(key))
	err := s.root.MkdirAll(filepath.Dir(dst), 0o700)
	if err == nil {
		err = s.root.Rename(rel(key), dst)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &blockedError{fmt.Sprintf("leaving %s as it is: can't set your version aside (%v)", key, err)}
	}
	s.Log("reverted %s (%s); your version is in %s", key, why, filepath.Join(s.Root, dst))
	return nil
}

func (s *Syncer) download(ctx context.Context, key string) (bool, error) {
	return s.fetch(ctx, key, false)
}

func (s *Syncer) fetch(ctx context.Context, key string, skipSame bool) (bool, error) {
	f, err := s.Remote.Get(ctx, s.st.Engagement, key)
	if client.StatusOf(err) == 404 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if e := s.st.Files[key]; skipSame && e != nil && e.ETag == f.ETag {
		if li, err := s.stat(key); err == nil && li.exists && li.hash == f.ETag {
			e.Owner = f.Owner
			return false, nil
		}
	}
	li, err := s.writeLocal(key, f.Data, !s.writable(key))
	if err != nil {
		return false, err
	}
	s.st.Files[key] = &Entry{ETag: f.ETag, Owner: f.Owner, MTime: li.mtime, Size: li.size}
	s.storeBase(key, f.ETag, f.Data)
	return true, nil
}

func (s *Syncer) removeLocal(key string) {
	delete(s.st.Files, key)
	if err := s.checkNoSymlinkParents(key); err != nil {
		s.Log("%v", err)
		return
	}
	if s.caseTwinOnDisk(key) {
		return
	}
	_ = s.root.Remove(rel(key))

	dir := path.Dir(key)
	for dir != "." {
		if err := s.root.Remove(rel(dir)); err != nil {
			break
		}
		dir = path.Dir(dir)
	}
}

func (s *Syncer) pull(ctx context.Context, rep *Report) error {
	if s.st.Cursor < 0 {
		if err := s.resync(ctx, rep); err != nil {
			return err
		}
		return s.retryBlocked(ctx, rep)
	}
	for {
		page, err := s.Remote.Changes(ctx, s.st.Engagement, s.st.Cursor, 500)
		if client.StatusOf(err) == 410 {
			s.Log("change log expired; resyncing from snapshot")
			if err := s.resync(ctx, rep); err != nil {
				return err
			}
			return s.retryBlocked(ctx, rep)
		}
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(page.Changes))
		for _, c := range page.Changes {
			keys = append(keys, c.Path)
		}
		s.prefetch("write", keys)
		pr := s.track("download", len(page.Changes), rep)
		for _, c := range page.Changes {
			if err := s.applyRemote(ctx, c.Path, c.Op, c.ETag, c.Owner, rep); err != nil {
				return err
			}
			pr.tick()
		}
		pr.end()
		s.st.Cursor = page.Next
		if !page.More {
			return s.retryBlocked(ctx, rep)
		}
	}
}

func (s *Syncer) applyRemote(ctx context.Context, key, op, etag, owner string, rep *Report) error {
	if c, err := pathnorm.Clean(key); err != nil || c != key {
		s.Log("ignoring an invalid path from the server: %q", key)
		return nil //nolint:nilerr // skip the bad entry and keep syncing the rest
	}
	if pathnorm.Ignored(key) {
		return nil
	}
	err := s.applyRemoteKey(ctx, key, op, etag, owner, rep)
	if isBlocked(err) {
		s.block(key, op, err)
		return nil
	}
	if err == nil && s.st.Blocked[key] {
		delete(s.st.Blocked, key)
	}
	return err
}

func (s *Syncer) block(key, op string, err error) {
	if op == "delete" {
		delete(s.st.Blocked, key)
		s.Log("skipping a remote delete: %v", err)
		return
	}
	if s.st.Blocked[key] {
		return
	}
	if s.st.Blocked == nil {
		s.st.Blocked = map[string]bool{}
	}
	s.st.Blocked[key] = true
	s.Log("skipping a remote change: %v; it arrives once that is fixed (sync carries on with everything else)", err)
}

func (s *Syncer) retryBlocked(ctx context.Context, rep *Report) error {
	keys := make([]string, 0, len(s.st.Blocked))
	for key := range s.st.Blocked {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if s.st.Files[key] != nil || s.checkNoSymlinkParents(key) != nil {
			if s.st.Files[key] != nil {
				delete(s.st.Blocked, key)
			}
			continue
		}
		fi, err := s.root.Lstat(rel(key))
		if err == nil && fi.Mode().IsRegular() {
			delete(s.st.Blocked, key)
			continue
		}
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		ok, err := s.download(ctx, key)
		if isBlocked(err) {
			continue
		}
		if err != nil {
			return err
		}
		delete(s.st.Blocked, key)
		if ok {
			rep.Pulled++
			s.Log("pulled %s: its path is free again", key)
		}
	}
	return nil
}

func (s *Syncer) applyRemoteKey(ctx context.Context, key, op, etag, owner string, rep *Report) error {
	if err := s.checkNoSymlinkParents(key); err != nil {
		return err
	}
	e := s.st.Files[key]
	if op == "delete" && e == nil && s.caseTwinOnDisk(key) {
		return nil
	}
	li, err := s.stat(key)
	if err != nil {
		return err
	}
	dirty := s.dirty(key, li)
	switch op {
	case "put":
		if e != nil && e.ETag == etag {
			e.Owner = owner
			return nil
		}
		if dirty && li.exists && li.hash != etag && s.oldCopy(key, li.hash) {
			ok, err := s.fetch(ctx, key, false)
			if err != nil {
				return err
			}
			if ok {
				rep.Pulled++
			}
			return nil
		}
		if dirty && li.exists && li.hash != etag {
			if s.writable(key) {
				merged, err := s.tryMerge(ctx, key, rep)
				if errors.Is(err, errMergeRace) {
					return nil
				}
				if err != nil {
					return err
				}
				if merged {
					return nil
				}
				if err := s.saveConflict(key, rep); err != nil {
					return err
				}
			} else {
				if err := s.quarantine(key, "you cannot write here"); err != nil {
					return err
				}
				rep.Reverted++
			}
		}
		ok, err := s.fetch(ctx, key, true)
		if err != nil {
			return err
		}
		if ok {
			rep.Pulled++
		}
	case "delete":
		if e == nil && !li.exists {
			return nil
		}
		if dirty && li.exists && s.writable(key) {
			delete(s.st.Files, key)
			s.Log("%s was deleted remotely but has local edits; keeping it", key)
			return nil
		}
		if dirty && li.exists {
			if err := s.quarantine(key, "deleted remotely, and you cannot write here"); err != nil {
				return err
			}
			rep.Reverted++
		}
		s.removeLocal(key)
		rep.Deleted++
	}
	return nil
}

func (s *Syncer) saveConflict(key string, rep *Report) error {
	data, _, err := s.readKey(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	cn := s.conflictName(key)
	if err == nil {
		_, err = s.writeLocal(cn, data, false)
	}
	if err != nil {
		return &blockedError{fmt.Sprintf("leaving %s as it is: can't save your version as %s (%v)", key, cn, err)}
	}
	rep.Conflicts++
	s.Log("conflict on %s: kept the server version; your version saved as %s", key, cn)
	return nil
}

func (s *Syncer) resync(ctx context.Context, rep *Report) error {
	lost := len(s.st.Files) == 0
	snap, err := s.Remote.Snapshot(ctx, s.st.Engagement)
	if err != nil {
		return err
	}
	if lost {
		if err := s.loadPast(ctx, snap); err != nil {
			return err
		}
	}
	keys := make([]string, 0, len(snap.Files))
	for _, f := range snap.Files {
		keys = append(keys, f.Path)
	}
	s.prefetch("write", keys)
	remote := map[string]client.FileMeta{}
	for _, f := range snap.Files {
		remote[f.Path] = f
	}
	var gone []string
	for key := range s.st.Files {
		if _, ok := remote[key]; !ok {
			gone = append(gone, key)
		}
	}
	sort.Strings(gone)
	pr := s.track("download", len(snap.Files)+len(gone), rep)
	for _, key := range gone {
		if e := s.st.Files[key]; e != nil {
			if err := s.applyRemote(ctx, key, "delete", "", e.Owner, rep); err != nil {
				return err
			}
		}
		pr.tick()
	}
	for _, f := range snap.Files {
		if err := s.applyRemote(ctx, f.Path, "put", f.ETag, f.Owner, rep); err != nil {
			return err
		}
		pr.tick()
	}
	pr.end()
	s.st.Cursor = snap.Seq
	return nil
}

func (s *Syncer) loadPast(ctx context.Context, snap client.Snapshot) error {
	local, err := s.scan()
	if err != nil {
		return err
	}
	current := map[string]string{}
	for _, f := range snap.Files {
		current[f.Path] = f.ETag
	}
	var ask []string
	for key := range local {
		if cur, ok := current[key]; ok {
			if li, err := s.stat(key); err == nil && li.exists && li.hash == cur {
				continue
			}
		}
		ask = append(ask, key)
	}
	if len(ask) == 0 {
		return nil
	}
	sort.Strings(ask)
	v, err := s.Remote.Versions(ctx, s.st.Engagement, ask)
	if st := client.StatusOf(err); st == 404 || st == 405 {
		s.Log("server has no file history; local copies that differ are kept as edits")
		return nil
	}
	if err != nil {
		return err
	}
	s.past = map[string]map[string]bool{}
	for p, tags := range v {
		set := map[string]bool{}
		for _, t := range tags {
			set[t] = true
		}
		s.past[p] = set
	}
	return nil
}

func (s *Syncer) oldCopy(key, hash string) bool {
	return s.past != nil && s.st.Files[key] == nil && s.past[key][hash]
}

func skipName(name string) bool {
	switch {
	case name == ".DS_Store", name == "Thumbs.db", name == "desktop.ini":
		return true
	case strings.HasPrefix(name, ".#"), strings.HasPrefix(name, "~$"), strings.HasPrefix(name, ".~lock."):
		return true
	case strings.HasSuffix(name, ".swp"), strings.HasSuffix(name, ".swx"), strings.HasSuffix(name, "~"),
		strings.HasSuffix(name, ".tmp"), strings.HasSuffix(name, ".crdownload"), strings.HasSuffix(name, ".part"):
		return true
	}
	return false
}

func (s *Syncer) skipOnce(key, format string, a ...any) {
	if !s.said[key] && !s.saying[key] {
		s.Log(format, a...)
	}
	s.saying[key] = true
}

func (s *Syncer) scan() (map[string]localInfo, error) {
	out := map[string]localInfo{}
	s.blind = map[string]string{}
	err := fs.WalkDir(s.root.FS(), ".", func(slash string, d fs.DirEntry, err error) error {
		if err != nil {
			if slash == "." {
				return err
			}
			s.blind[slash] = "can't be read"
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if slash == "." {
			return nil
		}
		if d.IsDir() {
			if slash == StateDir || pathnorm.Ignored(slash) || pathnorm.Ignored(slash+"/x") {
				return fs.SkipDir
			}
			if linkLike(d.Type()) {
				s.blind[slash] = "a symlink or junction"
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			s.blind[slash] = "a symlink or junction"
			s.skipOnce(slash, "skipping symlink %s (symlinks are never synced)", slash)
			return nil
		}
		if !d.Type().IsRegular() || skipName(d.Name()) {
			return nil
		}
		key, err := pathnorm.Clean(slash)
		if err != nil {
			s.skipOnce(slash, "skipping %s: %v", slash, err)
			return nil
		}
		if pathnorm.Ignored(key) {
			return nil
		}
		if key != slash {
			if err := s.root.Rename(rel(slash), rel(key)); err != nil {
				s.skipOnce(slash, "skipping %s: cannot normalize name: %v", slash, err)
				return nil
			}
		}
		li := localInfo{exists: true}
		if fi, err := d.Info(); err == nil && runtime.GOOS != "windows" {
			li.mtime, li.size = fi.ModTime().UnixNano(), fi.Size()
		}
		out[key] = li
		return nil
	})
	return out, err
}

func (s *Syncer) push(ctx context.Context, rep *Report) error {
	s.refused = nil
	files, err := s.scan()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var gone []string
	for key := range s.st.Files {
		if _, ok := files[key]; !ok {
			gone = append(gone, key)
		}
	}
	sort.Strings(gone)

	skip, gone, err := s.pushRenames(ctx, keys, gone)
	if err != nil {
		return err
	}
	gone = s.dropUnknown(gone)
	gone = s.breaker(gone)

	cand := map[string]bool{}
	for _, key := range keys {
		if !skip[key] && s.maybeChanged(key, files[key]) {
			cand[key] = true
		}
	}
	pr := s.track("upload", len(cand)+len(gone), rep)
	for _, key := range keys {
		if !cand[key] {
			continue
		}
		if err := s.pushOne(ctx, key, rep); err != nil {
			if !isBlocked(err) {
				return err
			}
			s.skipOnce(key, "skipping %s: %v", key, err)
		}
		pr.tick()
	}
	for key := range s.pending {
		if _, ok := files[key]; !ok {
			delete(s.pending, key)
		}
	}
	for key := range s.st.Renamed {
		if _, ok := files[key]; !ok || s.st.Files[key] != nil {
			delete(s.st.Renamed, key)
		}
	}
	for _, key := range gone {
		if err := s.pushDelete(ctx, key, rep); err != nil {
			if !isBlocked(err) {
				return err
			}
			s.skipOnce(key, "skipping %s: %v", key, err)
		}
		pr.tick()
	}
	pr.end()
	s.said = s.saying
	return nil
}

func (s *Syncer) maybeChanged(key string, li localInfo) bool {
	e := s.st.Files[key]
	if e == nil {
		return true
	}
	if e.SkippedHash != "" {
		return li.mtime != e.SkippedMTime || li.size != e.SkippedSize
	}
	return li.mtime != e.MTime || li.size != e.Size
}

const pushTries = 3

func (s *Syncer) pushOne(ctx context.Context, key string, rep *Report) error {
	return s.pushTry(ctx, key, rep, pushTries)
}

func (s *Syncer) quietTime(size int64) time.Duration {
	const mb = 1 << 20
	switch {
	case size > 10*mb:
		return 30 * time.Second
	case size >= mb:
		return 10 * time.Second
	default:
		return s.Settle
	}
}

func (s *Syncer) settling(key string, li localInfo) bool {
	if s.Settle <= 0 {
		return false
	}
	now := s.Now()
	if now.Sub(time.Unix(0, li.mtime)) >= s.quietTime(li.size) {
		return false
	}
	if s.pending == nil {
		s.pending = map[string]time.Time{}
	}
	first, ok := s.pending[key]
	if !ok {
		s.pending[key] = now
		return true
	}
	return s.MaxWait <= 0 || now.Sub(first) < s.MaxWait
}

func (s *Syncer) readUpload(key string, li localInfo) ([]byte, bool, error) {
	data, fi, err := s.readKey(key)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case isBlocked(err):
		s.Log("not uploading %s: %v", key, err)
		return nil, false, nil
	case err != nil:
		if berr := s.checkNoSymlinkParents(key); berr != nil {
			s.Log("not uploading %s: %v", key, berr)
			return nil, false, nil
		}
		return nil, false, err
	}
	if fi.ModTime().UnixNano() != li.mtime || fi.Size() != li.size {
		return nil, false, nil
	}
	if s.AfterRead != nil {
		s.AfterRead(key)
	}
	now, err := s.root.Lstat(rel(key))
	if err != nil || !now.Mode().IsRegular() || now.ModTime().UnixNano() != li.mtime || now.Size() != li.size || !os.SameFile(fi, now) {
		return nil, false, nil //nolint:nilerr // gone or changed while read: retried next cycle
	}
	return data, true, nil
}

func (s *Syncer) pushTry(ctx context.Context, key string, rep *Report, tries int) error {
	li, err := s.stat(key)
	if err != nil || !li.exists {
		delete(s.pending, key)
		return err
	}
	e := s.st.Files[key]
	if e != nil && li.hash == e.ETag {
		e.MTime, e.Size = li.mtime, li.size
		delete(s.pending, key)
		return nil
	}
	if e != nil && e.SkippedHash == li.hash {
		e.SkippedMTime, e.SkippedSize = li.mtime, li.size
		delete(s.pending, key)
		return nil
	}

	if tries == pushTries && s.settling(key, li) {
		rep.Waiting++
		return nil
	}
	if e == nil && s.oldCopy(key, li.hash) {
		s.removeLocal(key)
		rep.Deleted++
		s.Log("removed %s: it was deleted on the server, and this copy has no local edits", key)
		return nil
	}
	if !s.allowed("write", key) {
		if s.serverIgnored[key] {
			return nil
		}
		return s.revert(ctx, key, "you cannot write here", rep)
	}
	data, ok, err := s.readUpload(key, li)
	if err != nil || !ok {
		return err
	}
	if containsSecret(data, s.secrets) {
		s.Log("not uploading %s: it contains this device's ShadowSync private key; remove the key from the file", key)
		if e == nil {
			e = &Entry{}
			s.st.Files[key] = e
		}
		e.SkippedHash, e.SkippedMTime, e.SkippedSize = li.hash, li.mtime, li.size
		rep.Skipped++
		return nil
	}
	opts := client.PutOptions{IfNoneMatch: e == nil}
	if e != nil {
		opts.IfMatch = e.ETag
	}
	res, err := s.Remote.Put(ctx, s.st.Engagement, key, data, opts)
	if st := client.StatusOf(err); e == nil && s.st.Renamed[key] && (st == 409 || st == 400 || st == 403) {
		s.Log("can't upload %s, the new name of a renamed file, yet (%v); it stays where it is, untouched, and sync tries again", key, err)
		return nil
	}
	switch client.StatusOf(err) {
	case 0:
		if err != nil {
			return err
		}
		s.st.Files[key] = &Entry{ETag: res.ETag, Owner: res.Owner, MTime: li.mtime, Size: li.size}
		s.storeBase(key, res.ETag, data)
		delete(s.pending, key)
		delete(s.st.Renamed, key)
		rep.Pushed++
	case 412:
		if tries > 1 {
			merged, err := s.tryMerge(ctx, key, rep)
			if errors.Is(err, errMergeRace) {
				return nil
			}
			if err != nil {
				return err
			}
			if merged {
				return s.pushTry(ctx, key, rep, tries-1)
			}
		}
		if err := s.saveConflict(key, rep); err != nil {
			return err
		}
		if _, err := s.download(ctx, key); err != nil {
			return err
		}
	case 403:
		return s.revert(ctx, key, "server refused: "+err.Error(), rep)
	case 409, 400:
		if err := s.quarantine(key, "server refused: "+err.Error()); err != nil {
			return err
		}
		delete(s.st.Files, key)
		rep.Reverted++
		if s.refused == nil {
			s.refused = map[string]bool{}
		}
		s.refused[pathnorm.Fold(key)] = true
		if e != nil {
			_, _ = s.download(ctx, key)
		}
	case 413:
		s.Log("skipping %s: %v", key, err)
		if e == nil {
			e = &Entry{}
			s.st.Files[key] = e
		}
		e.SkippedHash, e.SkippedMTime, e.SkippedSize = li.hash, li.mtime, li.size
		rep.Skipped++
	default:
		return err
	}
	return nil
}

func (s *Syncer) revert(ctx context.Context, key, why string, rep *Report) error {
	if err := s.quarantine(key, why); err != nil {
		return err
	}
	rep.Reverted++
	if e := s.st.Files[key]; e != nil && e.ETag != "" {
		delete(s.st.Files, key)
		_, err := s.download(ctx, key)
		return err
	}
	delete(s.st.Files, key)
	return nil
}

func (s *Syncer) pushDelete(ctx context.Context, key string, rep *Report) error {
	e := s.st.Files[key]
	if e.ETag == "" || pathnorm.Ignored(key) {
		delete(s.st.Files, key)
		return nil
	}
	if s.refused[pathnorm.Fold(key)] {
		s.Log("not deleting %s on the server: the same name in different case was just refused, so the server's copy is restored", key)
		rep.Reverted++
		delete(s.st.Files, key)
		_, err := s.download(ctx, key)
		return err
	}
	if !s.allowed("delete", key) {
		s.Log("restoring %s (deleted locally, but you cannot delete it)", key)
		rep.Reverted++
		delete(s.st.Files, key)
		_, err := s.download(ctx, key)
		return err
	}
	err := s.Remote.Delete(ctx, s.st.Engagement, key, e.ETag)
	switch client.StatusOf(err) {
	case 0:
		if err != nil {
			return err
		}
		delete(s.st.Files, key)
		rep.Deleted++
	case 404:
		delete(s.st.Files, key)
	case 412, 403:
		delete(s.st.Files, key)
		rep.Reverted++
		if _, err := s.download(ctx, key); err != nil {
			return err
		}
	default:
		return err
	}
	return nil
}

func SecretNeedles(pemText string) [][]byte {
	var body strings.Builder
	for _, line := range strings.Split(pemText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-----") || strings.Contains(line, ":") {
			continue
		}
		body.WriteString(line)
	}
	b := body.String()
	const n = 24
	if len(b) < 2*n {
		return nil
	}
	return [][]byte{[]byte(b[len(b)-n:]), []byte(b[len(b)-n-16 : len(b)-16])}
}

func compact(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		case c == '\\' && i+1 < len(data) && (data[i+1] == 'n' || data[i+1] == 'r'):
			i++
		default:
			out = append(out, c)
		}
	}
	return out
}

func containsSecret(data []byte, needles [][]byte) bool {
	if len(needles) == 0 {
		return false
	}
	c := compact(data)
	for _, nd := range needles {
		if bytes.Contains(c, nd) {
			return true
		}
	}
	return false
}
