//go:build js

package codex

import (
	"os"
	"os/exec"
)

// The browser cannot start a child process, so this path is never reached
// there; these exist to keep the package compiling for the web build.

func setProcGroup(*exec.Cmd) {}

func killProcGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return p.Kill()
}

func procAlive(pid int) bool {
	_, err := os.FindProcess(pid)
	return err == nil
}
