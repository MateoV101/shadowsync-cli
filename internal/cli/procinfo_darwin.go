//go:build darwin

package cli

import (
	"bytes"

	"golang.org/x/sys/unix"
)

func procInfo(pid int) (ppid int, name string, ok bool) {
	if pid <= 0 {
		return 0, "", false
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid {
		return 0, "", false
	}
	comm := kp.Proc.P_comm[:]
	if i := bytes.IndexByte(comm, 0); i >= 0 {
		comm = comm[:i]
	}
	return int(kp.Eproc.Ppid), string(comm), true
}
