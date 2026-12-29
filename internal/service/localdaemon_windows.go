//go:build windows

package service

import (
	"os"
	"os/exec"
	"syscall"
)

// SpawnDetached starts a background process in its own process group so it
// keeps running after this process exits.
func SpawnDetached(path string, args ...string) (int, error) {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	return pid, nil
}

// StopDetached asks a detached process to stop.
func StopDetached(pid int) error {
	if pid <= 0 {
		return nil
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}
