//go:build !js

package main

import (
	"testing"
)

// TestDesktopSourceSelection is ⑤: the desktop rule, both branches, with no
// database and no hub. ROOST_HUB set → the HTTP source; unset → the M0-H direct
// read, which is every earlier milestone's behaviour.
func TestDesktopSourceSelection(t *testing.T) {
	// No hub: the direct read.
	src := desktopSource(resolveHubConfig(getenvFrom(nil), nil))
	if _, ok := src.(*hermesSource); !ok {
		t.Fatalf("no ROOST_HUB: source = %T, want *hermesSource (the direct read)", src)
	}

	// A token alone does not make a hub: the address is what selects it.
	src = desktopSource(resolveHubConfig(getenvFrom(map[string]string{"ROOST_TOKEN": "tok"}), nil))
	if _, ok := src.(*hermesSource); !ok {
		t.Fatalf("ROOST_TOKEN only: source = %T, want *hermesSource", src)
	}

	// ROOST_HUB: the HTTP source, with the token the environment gave it.
	src = desktopSource(resolveHubConfig(getenvFrom(map[string]string{
		"ROOST_HUB":   "127.0.0.1:7799",
		"ROOST_TOKEN": "tok",
	}), nil))
	http, ok := src.(*httpSource)
	if !ok {
		t.Fatalf("ROOST_HUB: source = %T, want *httpSource", src)
	}
	if http.base != "http://127.0.0.1:7799" || http.token != "tok" {
		t.Errorf("http source = %q / %q, want the environment's pair", http.base, http.token)
	}

	// And the desktop build has no hub panel: its hub is the environment's.
	if cfg := defaultConfig(); cfg.hubPanel {
		t.Error("the desktop build shows the web hub panel")
	}
}
