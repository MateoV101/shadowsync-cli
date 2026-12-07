//go:build !darwin && !linux

package cli

import (
	"errors"
	"os"
)

func cbreak(*os.File) (func(), error) { return nil, errors.New("not supported") }

func readSecret(prompt string) (string, error) { return readLine(prompt) }
