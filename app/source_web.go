//go:build js

package main

import "os"

// defaultConfig is the web build: always the hub, never the database.
//
// A browser cannot reach a loopback service on the user's machine (no socket, no
// token), so there is no direct path to fall back to. From M4-H2 that is a state
// the app can leave: with no hub configured the main area says "Set a hub to
// continue" and the Hub panel takes a URL and a token.
//
// The hub comes from ROOST_HUB / ROOST_TOKEN when the page was built or run
// with them, else from localStorage (roost.hub / roost.token), which is what
// the panel saves (hubstore_js.go).
func defaultConfig() appConfig { return webConfig(os.Getenv, webStore()) }
