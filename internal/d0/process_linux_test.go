//go:build linux

package d0

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A live child is the negative control for the /proc walker; an empty result
// must not make the no-agent assertion pass by accident.
func TestD0ProcessTreeSeesChild(t *testing.T) {
	if os.Getenv("ROOST_D0_CHILD") == "1" {
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestD0ProcessTreeSeesChild$")
	cmd.Env = append(os.Environ(), "ROOST_D0_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child readiness: %q, %v", line, err)
	}
	children, err := descendants(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range children {
		if pid == cmd.Process.Pid {
			return
		}
	}
	t.Fatalf("live child %d missing from %v", cmd.Process.Pid, children)
}

// Read only the launched process's thread children, never unrelated processes
// or the user's running agents. All threads matter: Go may fork on any thread.
func descendants(pid int) ([]int, error) {
	paths, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
	if err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	var out []int
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, field := range strings.Fields(string(b)) {
			child, err := strconv.Atoi(field)
			if err != nil {
				return nil, err
			}
			if seen[child] {
				continue
			}
			seen[child] = true
			out = append(out, child)
			nested, err := descendants(child)
			if err != nil {
				return nil, err
			}
			out = append(out, nested...)
		}
	}
	return out, nil
}

func TestD0CodexProcessTree(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "roostd")
	build := exec.Command("go", "build", "-o", bin, "./cmd/roostd")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := os.Mkdir(filepath.Join(dir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "serve", "--agent", "codex", "--listen", addr, "--token", "d0-test")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	if paths, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid)); len(paths) == 0 {
		t.Fatal("cannot observe launched process tree")
	}
	stop := make(chan struct{})
	observed := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			children, err := descendants(pid)
			if err != nil {
				observed <- err
				return
			}
			if len(children) > 0 {
				observed <- fmt.Errorf("read-only Codex hub spawned descendants: %v", children)
				return
			}
			select {
			case <-stop:
				observed <- nil
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() {
		close(stop)
		if err := <-observed; err != nil {
			t.Error(err)
		}
	}()
	client := &http.Client{Timeout: time.Second}
	call := func(method, path, body string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, strings.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer d0-test")
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode, nil
	}
	for {
		code, err := call("GET", "/api/v1/agents", "")
		if err == nil && code == 200 {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("hub did not start: %v, status %d", err, code)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, path := range []string{"/api/v1/sessions", "/api/v1/sessions/existing/send"} {
		if code, err := call("POST", path, `{"text":"D0 probe"}`); err != nil || code != 501 {
			t.Fatalf("%s: status %d, error %v; want 501", path, code, err)
		}
	}
	if code, err := call("GET", "/api/v1/sessions", ""); err != nil || code != 200 {
		t.Fatalf("read-only list: status %d, error %v", code, err)
	}
}
