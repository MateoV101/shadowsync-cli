//go:build windows

package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func execReplace(ctx context.Context, bin string, argv, env []string) error {
	cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, argv[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return &exitError{code: ee.ExitCode()}
	case err != nil:
		return err
	}
	return nil
}

func detachAttr() *syscall.SysProcAttr { return nil }

func stopProcess(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
