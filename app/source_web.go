//go:build js

package main

import "os"

// defaultConfig is the web build: always the hub, never the database.
//
// A browser cannot open ~/.hermes/state.db — modernc.org/sqlite has no js/wasm
// build (docs/M3-H1.md §3.1) — so there is no direct path to fall back to. The
// old web source reported that limitation as an error; from M4-H2 the same
// situation is a state the app can leave: with no hub configured the main area
// says "Set a hub to continue" and the Hub panel takes a URL and a token.
//
// The hub comes from ROOST_HUB / ROOST_TOKEN when the page was built or run
// with them, else from localStorage (roost.hub / roost.token), which is what
// the panel saves (hubstore_js.go).
func defaultConfig() appConfig { return webConfig(os.Getenv, webStore()) }
