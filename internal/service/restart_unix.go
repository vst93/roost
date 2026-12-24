//go:build !windows

package service

import (
	"os"
	"syscall"
)

// RestartRunning restarts the installed service, or replaces the current
// process image with execPath (a fresh `serve` with the same arguments) when
// roostd runs in the foreground. It never returns on success.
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
	return syscall.Exec(execPath, append([]string{execPath}, args...), os.Environ())
}
