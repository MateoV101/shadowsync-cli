//go:build darwin || linux

package cli

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func cbreak(f *os.File) (func(), error) {
	fd := int(f.Fd())
	t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return nil, err
	}
	old := *t
	t.Lflag &^= unix.ICANON | unix.ECHO
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, t); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, ioctlSetTermios, &old) }, nil
}

func readSecret(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	fd := int(os.Stdin.Fd())
	t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return readLine("")
	}
	old := *t
	t.Lflag &^= unix.ECHO
	t.Lflag |= unix.ICANON
	if err := unix.IoctlSetTermios(fd, ioctlSetTermios, t); err != nil {
		return "", err
	}
	defer func() {
		_ = unix.IoctlSetTermios(fd, ioctlSetTermios, &old)
		fmt.Fprintln(os.Stderr)
	}()
	line, err := stdinReader.ReadString('\n')
	return strings.TrimSpace(line), err
}
