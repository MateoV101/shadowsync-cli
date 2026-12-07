package skill

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed shadowsync
var files embed.FS

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

var identity = regexp.MustCompile(`(?s)<!-- ss:identity -->.*?<!-- /ss:identity -->\n?`)

func Personalize(b []byte, me string) []byte {
	if !validName.MatchString(me) {
		return identity.ReplaceAllFunc(b, func(m []byte) []byte {
			s := strings.TrimPrefix(string(m), "<!-- ss:identity -->\n")
			return []byte(strings.Replace(s, "<!-- /ss:identity -->", "", 1))
		})
	}
	b = identity.ReplaceAll(b, []byte("**You are operator `"+me+"`.** Your own folder is `operators/"+me+"/`. Every path below is already filled in with your name; `<name>` stands for other operators.\n"))
	return []byte(strings.ReplaceAll(string(b), "<me>", me))
}

func Install(dir, me string) error {
	dst := filepath.Join(dir, "shadowsync")
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return fs.WalkDir(files, "shadowsync", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.HasSuffix(p, ".md") {
			b = Personalize(b, me)
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func ReadFile(name string) ([]byte, error) { return files.ReadFile("shadowsync/" + name) }
