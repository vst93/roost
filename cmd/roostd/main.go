// Command roostd runs Roost's standalone headless remote relay server,
// exposing authenticated HTTP(S) and Unix-socket endpoints that proxy local
// Hermes, herdr-tui, and herdr-core runtimes to remote desktop clients.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/relay"
)

func main() {
	var (
		listen    = flag.String("listen", "127.0.0.1:9443", "HTTP listen address")
		sock      = flag.String("socket", "", "Optional Unix domain socket path")
		token     = flag.String("token", os.Getenv("ROOST_RELAY_TOKEN"), "Bearer token (required unless -gen-token is passed)")
		genToken  = flag.Bool("gen-token", false, "Generate an ephemeral bearer token and print it to stdout")
		hermesURL = flag.String("hermes", "http://127.0.0.1:9119", "Local Hermes base URL")
		herdrSock = flag.String("herdr-tui", herdrtui.Discover(), "Local herdr TUI socket path")
		hcSock    = flag.String("herdr-core", herdrcore.Discover(), "Local herdr-core socket path")
	)
	flag.Parse()

	tok := *token
	if tok == "" && *genToken {
		tok = relay.GenerateToken()
		fmt.Printf("ROOST_RELAY_TOKEN=%s\n", tok)
	}
	if tok == "" {
		log.Fatal("roostd: refusing to start without -token, ROOST_RELAY_TOKEN, or -gen-token")
	}

	var targets []relay.Target
	if *hermesURL != "" {
		targets = append(targets, relay.Target{ID: "hermes", Kind: "hermes", Addr: *hermesURL})
	}
	if *herdrSock != "" {
		targets = append(targets, relay.Target{ID: "herdr-tui", Kind: "herdr-tui", Addr: *herdrSock})
	}
	if *hcSock != "" {
		targets = append(targets, relay.Target{ID: "herdr-core", Kind: "herdr-core", Addr: *hcSock})
	}

	srv := relay.NewServer(relay.Config{
		ListenAddr: *listen,
		SocketPath: *sock,
		Token:      tok,
		Targets:    targets,
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.Start(ctx); err != nil {
		log.Fatalf("roostd: %v", err)
	}
	log.Printf("roostd listening on %s (targets=%d)", *listen, len(targets))
	<-ctx.Done()
	_ = srv.Close()
}
