//go:build unix

package cli

import (
	"context"
	"syscall"
)

func execReplace(_ context.Context, bin string, argv, env []string) error {
	return syscall.Exec(bin, argv, env)
}

func detachAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func stopProcess(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
