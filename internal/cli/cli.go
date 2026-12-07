package cli

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

func Main(buildVersion string, args []string) int {
	version = resolveVersion(buildVersion)
	setClientIdentity()
	return exitCode(run(args))
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.err != nil {
			printError(ee.err)
		}
		return ee.code
	}
	printError(err)
	return 1
}

func run(argv []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(argv) == 0 {
		if !interactive() {
			printOverview(os.Stdout)
			return &exitError{code: 2}
		}
		if os.Getenv("TERM") == "dumb" {
			printOverview(os.Stdout)
			return nil
		}
		args := runHome(ctx)
		if args == nil {
			return nil
		}

		return execReplace(ctx, selfPath(), append([]string{"ss"}, args...), os.Environ())
	}
	return dispatch(ctx, argv[0], argv[1:])
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
