package vaultsync

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

type blockedError struct{ msg string }

func (e *blockedError) Error() string { return e.msg }

func isBlocked(err error) bool {
	var b *blockedError
	return errors.As(err, &b)
}

func rel(key string) string { return filepath.FromSlash(key) }

func stateRel(parts ...string) string {
	return filepath.Join(append([]string{StateDir}, parts...)...)
}

func (s *Syncer) openRoot() error {
	r, err := os.OpenRoot(s.Root)
	if err != nil {
		return err
	}
	if s.root != nil {
		_ = s.root.Close()
	}
	s.root = r
	return nil
}

func (s *Syncer) Close() error {
	if s.root == nil {
		return nil
	}
	err := s.root.Close()
	s.root = nil
	return err
}

func (s *Syncer) createTemp(prefix string) (string, *os.File, error) {
	if err := s.root.MkdirAll(stateRel("tmp"), 0o700); err != nil {
		return "", nil, err
	}
	var err error
	for range 100 {
		name := stateRel("tmp", prefix+rand.Text())
		var f *os.File
		f, err = s.root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return name, f, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return "", nil, err
}

func (s *Syncer) writeState(name string, data []byte, durable bool) error {
	tmp, f, err := s.createTemp("st-")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	var serr error
	if durable {
		serr = f.Sync()
	}
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = s.root.Remove(tmp)
		return err
	}
	if err := s.root.Rename(tmp, name); err != nil {
		_ = s.root.Remove(tmp)
		return err
	}
	return nil
}

func linkLike(m fs.FileMode) bool {
	return m&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

func (s *Syncer) blockedParent(key string) (dir, why string) {
	var dirs []string
	for d := path.Dir(key); d != "." && d != "/"; d = path.Dir(d) {
		dirs = append(dirs, d)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		fi, err := s.root.Lstat(rel(dirs[i]))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", ""
		case err != nil:
			return dirs[i], "can't be read"
		case linkLike(fi.Mode()):
			return dirs[i], "a symlink or junction"
		case !fi.IsDir():
			return dirs[i], "a file"
		}
	}
	return "", ""
}

func (s *Syncer) checkNoSymlinkParents(key string) error {
	if dir, why := s.blockedParent(key); dir != "" {
		return &blockedError{fmt.Sprintf("refusing to touch %s: %s is %s, not a folder in the vault", key, dir, why)}
	}
	return nil
}

func (s *Syncer) readKey(key string) ([]byte, os.FileInfo, error) {
	if err := s.checkNoSymlinkParents(key); err != nil {
		return nil, nil, err
	}
	f, err := s.root.Open(rel(key))
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, &blockedError{key + " is not a regular file"}
	}
	b, err := io.ReadAll(f)
	return b, fi, err
}
