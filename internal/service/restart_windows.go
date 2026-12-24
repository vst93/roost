//go:build windows

package service

import (
	"os"
	"os/exec"
)

// RestartRunning restarts the installed service, or starts a fresh copy of
// the binary and exits this process when roostd runs in the foreground.
func RestartRunning(execPath string, args []string) error {
	if execPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		execPath = exe
	}
	if ok, err := RestartServiceIfInstalled(); err == nil && ok {
		return nil
	}
	cmd := exec.Command(execPath, args...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
