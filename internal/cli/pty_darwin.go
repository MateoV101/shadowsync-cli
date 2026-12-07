//go:build darwin

package cli

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	ioctlGetTermios = unix.TIOCGETA
	ioctlSetTermios = unix.TIOCSETA
)

func ioctl(fd int, req uint, arg uintptr) error {
	//nolint:staticcheck // SA1019: unix.Syscall is deprecated, but x/sys exports no libSystem wrapper for these PTY ioctls
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), arg); e != 0 {
		return e
	}
	return nil
}

func openPTY() (*os.File, string, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	var buf [128]byte
	for _, step := range []func() error{
		func() error { return ioctl(fd, unix.TIOCPTYGRANT, 0) },
		func() error { return ioctl(fd, unix.TIOCPTYUNLK, 0) },
		func() error { return ioctl(fd, unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&buf[0]))) }, //nolint:gosec // G103: the kernel fills buf (128 bytes, as TIOCPTYGNAME requires)
	} {
		if err := step(); err != nil {
			unix.Close(fd)
			return nil, "", err
		}
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), string(buf[:n]), nil
}
