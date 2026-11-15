//go:build unix

package codex

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcGroup puts the child in its own process group so the whole tree can be
// killed at once: codex spawns the sandboxed command as a child, and an orphan
// would keep running (and keep writing to the rollout) after roost gave up.
func setProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcGroup kills the child and everything it started.
func killProcGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}

// procAlive reports whether pid is still running. Used by tests to prove the
// grandchild died with the group.
func procAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil
}
