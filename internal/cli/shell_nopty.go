//go:build !darwin && !linux

package cli

import (
	"context"
	"errors"
	"os"

	"github.com/MateoV101/shadowsync-cli/internal/vault"
)

func isTerminal(*os.File) bool { return false }

func termWidth(*os.File) int { return 0 }

func recordingHere() bool { return false }

func runRecordedShell(context.Context, string, map[string]string, *vault.Info, bool) (int, error) {
	return 0, errors.New("recorded terminals need macOS or Linux; ss claude and ss codex work here")
}

const canPrompt = false
