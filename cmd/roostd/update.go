package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/serverupdate"
	"github.com/vst93/roost/internal/service"
)

func runUpdateCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("roostd update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: roostd update [flags]\n\nDownload, verify and install a roostd release over this binary.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	pinned := fs.String("version", "", "Install this version (default: newest stable release)")
	preRelease := fs.Bool("pre-release", false, "Update to preview releases instead of stable releases")
	checkOnly := fs.Bool("check", false, "Only report whether a newer release exists")
	mirror := fs.String("mirror", "", "Use this GitHub mirror prefix (e.g. https://gh-proxy.com)")
	skipGithub := fs.Bool("skip-github", false, "Download through mirrors only")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "roostd: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	opts := serverupdate.Options{
		Current:     version,
		Version:     *pinned,
		Mirror:      *mirror,
		SkipGitHub:  *skipGithub,
		Prereleases: *preRelease,
		Log:         func(s string) { fmt.Fprintf(stderr, "  ▸ %s\n", s) },
	}
	if *checkOnly {
		latest, err := serverupdate.Latest(context.Background(), opts)
		if err != nil {
			fmt.Fprintf(stderr, "roostd: %v\n", err)
			return 1
		}
		if serverupdate.Compare(latest, version) > 0 {
			fmt.Fprintf(stdout, "roostd %s installed; %s available\n", version, latest)
		} else {
			fmt.Fprintf(stdout, "roostd %s is up to date\n", version)
		}
		return 0
	}
	res, err := serverupdate.Update(context.Background(), opts)
	if err != nil {
		fmt.Fprintf(stderr, "roostd: %v\n", err)
		return 1
	}
	if !res.Changed {
		fmt.Fprintf(stdout, "roostd %s is already up to date\n", res.From)
		return 0
	}
	fmt.Fprintf(stdout, "roostd updated %s -> %s (%s)\n", res.From, res.To, res.ExePath)
	restarted, err := service.RestartServiceIfInstalled()
	if err != nil {
		fmt.Fprintf(stderr, "roostd: restart failed: %v\n", err)
		return 1
	}
	if restarted {
		fmt.Fprintln(stdout, "service restarted with the new version")
	} else {
		fmt.Fprintln(stdout, "restart roostd to use the new version")
	}
	return 0
}

var updateGate sync.Mutex

// remoteServerUpdate is the POST /v1/server/update hook: a remote client asks
// the running server to upgrade itself to target (empty = newest release on
// the running build's channel: preview builds keep receiving previews, stable
// builds get stable releases) and restart. roostd runs no periodic check; this
// is the trigger. The restart is scheduled just far enough out that the relay
// answers the request first.
func remoteServerUpdate(ctx context.Context, target string) (string, bool, error) {
	if !updateGate.TryLock() {
		return "", false, errors.New("an update is already in progress")
	}
	defer updateGate.Unlock()
	opts := serverupdate.Options{
		Current:     version,
		Version:     target,
		Prereleases: serverupdate.IsPrerelease(version),
	}
	res, err := serverupdate.Update(ctx, opts)
	if err != nil {
		return "", false, err
	}
	if !res.Changed {
		return res.To, false, nil
	}
	go func() {
		time.Sleep(800 * time.Millisecond)
		_ = service.RestartRunning(res.ExePath, os.Args[1:])
	}()
	return res.To, true, nil
}

func serverStatusPayload() any {
	payload := map[string]any{"version": version, "os": runtime.GOOS, "arch": runtime.GOARCH}
	if b, err := service.Current(); err == nil {
		if st, err := b.Status(); err == nil {
			payload["service"] = st
		}
	}
	return payload
}
