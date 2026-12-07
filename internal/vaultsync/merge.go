package vaultsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/MateoV101/shadowsync-cli/internal/client"
	"github.com/MateoV101/shadowsync-cli/internal/merge3"
)

const MaxMergeSize = 1 << 20

var mergeExt = map[string]bool{".md": true, ".markdown": true, ".txt": true}

func mergeable(key string, data []byte) bool {
	return mergeExt[strings.ToLower(path.Ext(key))] && len(data) <= MaxMergeSize &&
		utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

func baseDir() string { return stateRel("base") }

func baseFile(etag string) string { return stateRel("base", etag) }

func validETag(etag string) bool {
	if len(etag) != 64 {
		return false
	}
	_, err := hex.DecodeString(etag)
	return err == nil
}

func (s *Syncer) storeBase(key, etag string, data []byte) {
	if !validETag(etag) || !mergeable(key, data) {
		return
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != etag {
		return
	}
	p := baseFile(etag)
	if _, err := s.root.Stat(p); err == nil {
		return
	}
	if err := s.root.MkdirAll(baseDir(), 0o700); err != nil {
		return
	}
	_ = s.writeState(p, data, false)
}

func (s *Syncer) readBase(etag string) ([]byte, bool) {
	if !validETag(etag) {
		return nil, false
	}
	b, err := s.root.ReadFile(baseFile(etag))
	if err != nil {
		return nil, false
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != etag {
		return nil, false
	}
	return b, true
}

func (s *Syncer) backfillBase(key string, e *Entry) {
	if e == nil || e.ETag == "" || !mergeExt[strings.ToLower(path.Ext(key))] {
		return
	}
	if _, err := s.root.Stat(baseFile(e.ETag)); err == nil {
		return
	}
	data, _, err := s.readKey(key)
	if err != nil {
		return
	}

	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) == e.ETag {
		s.storeBase(key, e.ETag, data)
	}
}

func (s *Syncer) pruneBases() {
	ents, err := fs.ReadDir(s.root.FS(), baseDir())
	if err != nil {
		return
	}
	keep := make(map[string]bool, len(s.st.Files))
	for _, e := range s.st.Files {
		keep[e.ETag] = true
	}
	for _, d := range ents {
		if !keep[d.Name()] {
			_ = s.root.Remove(baseFile(d.Name()))
		}
	}
}

var errMergeRace = errors.New("file changed during merge")

func (s *Syncer) tryMerge(ctx context.Context, key string, rep *Report) (bool, error) {
	e := s.st.Files[key]
	if e == nil || !mergeExt[strings.ToLower(path.Ext(key))] {
		return false, nil
	}
	base, ok := s.readBase(e.ETag)
	if !ok {
		return false, nil
	}
	before, err := s.root.Lstat(rel(key))
	if err != nil || !before.Mode().IsRegular() {
		return false, nil //nolint:nilerr // no local regular file: nothing to merge, the caller decides
	}
	local, _, err := s.readKey(key)
	if err != nil || !mergeable(key, local) {
		return false, nil //nolint:nilerr // unreadable or not text: not mergeable, the caller decides
	}
	f, err := s.Remote.Get(ctx, s.st.Engagement, key)
	if client.StatusOf(err) == 404 {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if !s.writable(key) || !mergeable(key, f.Data) {
		return false, nil
	}
	merged, ok := merge3.Merge(base, local, f.Data)
	if !ok {
		return false, nil
	}

	now, err := s.root.Lstat(rel(key))
	if err != nil || now.ModTime() != before.ModTime() || now.Size() != before.Size() {
		return false, errMergeRace
	}
	li, err := s.writeLocal(key, merged, false)
	if err != nil {
		return false, err
	}
	s.storeBase(key, f.ETag, f.Data)
	ne := &Entry{ETag: f.ETag, Owner: f.Owner}
	if bytes.Equal(merged, f.Data) {
		ne.MTime, ne.Size = li.mtime, li.size
	} else {
		ne.Size = -1
	}
	s.st.Files[key] = ne
	rep.Merged++
	s.Log("merged changes from the server into %s", key)
	return true, nil
}
