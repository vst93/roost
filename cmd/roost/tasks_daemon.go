package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/tasks"
)

// runTasksDaemonIfAsked serves the local Tasks service in its own process when
// the window started `roost --tasks-daemon`. The window talks to it over HTTP
// like any roostd, so the process outlives the window when the person asked
// tasks to keep running.
func runTasksDaemonIfAsked() bool {
	if len(os.Args) < 2 || os.Args[1] != "--tasks-daemon" {
		return false
	}
	dir, err := configDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "roost tasks daemon:", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := tasks.ServeLocalDaemon(ctx, dir, daemonHerdrSocket(dir)); err != nil {
		fmt.Fprintln(os.Stderr, "roost tasks daemon:", err)
		os.Exit(1)
	}
	return true
}

// daemonHerdrSocket is the herdr socket the daemon drives: the first local
// herdr-tui source in the settings, else herdr's default socket.
func daemonHerdrSocket(dir string) string {
	if settings, err := store.Open(dir); err == nil && settings != nil {
		for _, src := range settings.Get().Sources {
			if src.Kind != core.KindHerdrTUI || src.Transport == "relay-http" || src.Transport == "ssh" || src.Addr == "" {
				continue
			}
			return src.Addr
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "herdr", "herdr.sock")
}
