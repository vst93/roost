package tasks

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	hookTimeout   = 15 * time.Minute
	hookMaxOutput = 64 * 1024
)

// cappedBuffer keeps the first limit bytes written and silently drops the
// rest, so a chatty hook never exhausts memory or blocks on a full pipe.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			c.buf.Write(p[:remaining])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

// runHook runs one user-configured shell command in dir (Unix: /bin/sh -c,
// Windows: cmd /C). The environment is the inherited one, unchanged: no proxy
// is injected and no extra arguments are appended. stdout and stderr are
// merged and truncated to 64KB. An empty command returns ("", false, nil). A
// timeout (15 minutes, or the caller's earlier deadline) returns an error while
// keeping whatever output was already read.
func runHook(ctx context.Context, dir, command string) (output string, ran bool, err error) {
	if strings.TrimSpace(command) == "" {
		return "", false, nil
	}
	c, cancel := context.WithTimeout(ctx, hookTimeout)
	defer cancel()
	var shell string
	var args []string
	if runtime.GOOS == "windows" {
		shell = "cmd"
		args = []string{"/C", command}
	} else {
		shell = "/bin/sh"
		args = []string{"-c", command}
	}
	cmd := exec.CommandContext(c, shell, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.WaitDelay = 3 * time.Second
	out := &cappedBuffer{limit: hookMaxOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	runErr := cmd.Run()
	output = out.buf.String()
	if runErr == nil {
		return output, true, nil
	}
	if c.Err() != nil {
		return output, true, fmt.Errorf("hook stopped: %w", c.Err())
	}
	return output, true, runErr
}
