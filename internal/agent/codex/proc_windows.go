//go:build windows

package codex

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// createNewProcessGroup is CREATE_NEW_PROCESS_GROUP (winbase.h). Declared here
// rather than taken from syscall so the build does not depend on which Windows
// constants a given Go version happens to export.
const createNewProcessGroup = 0x00000200

// setProcGroup puts the child in its own process group. Windows has no
// negative-pid kill, so the group is used only to keep Ctrl-Break from the
// console out of the child; the tree is killed in killProcGroup.
func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

// killProcGroup kills the child and its descendants. taskkill /T is the only
// way to reach grandchildren without a Job Object, which would need x/sys.
func killProcGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run(); err != nil {
		// No taskkill (or it refused): at least kill the leader.
		return p.Kill()
	}
	return nil
}

// procAlive reports whether pid is still running. os.FindProcess on Windows
// actually opens the process and fails when it is gone.
func procAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	_ = p.Release()
	return true
}
