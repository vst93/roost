//go:build !windows

package service

import (
	"os"
	"os/exec"
	"syscall"
)

// SpawnDetached starts a background process in its own session so it keeps
// running after this process exits, and reaps it in the background so no
// zombie is left while we are alive.
func SpawnDetached(path string, args ...string) (int, error) {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devNull, devNull, devNull
	if err := cmd.Start(); err != nil {
		_ = devNull.Close()
		return 0, err
	}
	_ = devNull.Close()
	pid := cmd.Process.Pid
	go func() { _ = cmd.Wait() }()
	return pid, nil
}

// StopDetached asks a detached process to stop.
func StopDetached(pid int) error {
	if pid <= 0 {
		return nil
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}
