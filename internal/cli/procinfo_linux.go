//go:build linux

package cli

import (
	"os"
	"strconv"
	"strings"
)

func procInfo(pid int) (ppid int, name string, ok bool) {
	if pid <= 0 {
		return 0, "", false
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, "", false
	}
	s := string(b)
	open, closing := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || closing < open {
		return 0, "", false
	}
	f := strings.Fields(s[closing+1:])
	if len(f) < 2 {
		return 0, "", false
	}
	p, err := strconv.Atoi(f[1])
	if err != nil {
		return 0, "", false
	}
	return p, s[open+1 : closing], true
}
