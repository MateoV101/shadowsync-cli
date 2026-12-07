//go:build !darwin && !linux

package cli

func procInfo(int) (int, string, bool) { return 0, "", false }
