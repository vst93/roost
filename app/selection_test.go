//go:build !js

package main

import (
	"testing"
)

// TestDesktopSourceSelection is ⑤: the desktop rule, both branches, with no
// database and no hub. ROOST_HUB set → the HTTP source; unset → the M0-H direct
// read, which is every earlier milestone's behaviour.
func TestDesktopSourceSelection(t *testing.T) {
	// Nothing configured: the direct read, on the service's default port.
	hermes := defaultSettings().Hermes
	src := desktopSource(hermes, endpoint{})
	if h, ok := src.(*hermesSource); !ok {
		t.Fatalf("no hub: source = %T, want *hermesSource (the direct read)", src)
	} else if h.cfg == nil || h.cfg.URL != hermes.URL {
		t.Fatalf("no hub: source talks to %+v, want the default Hermes endpoint", h.cfg)
	}

	// A token alone does not make a hub: the address is what selects it.
	src = desktopSource(hermes, resolveHubConfig(getenvFrom(map[string]string{"ROOST_TOKEN": "tok"}), nil))
	if _, ok := src.(*hermesSource); !ok {
		t.Fatalf("ROOST_TOKEN only: source = %T, want *hermesSource", src)
	}

	// A hub: the HTTP source, with the token the environment gave it.
	src = desktopSource(hermes, resolveHubConfig(getenvFrom(map[string]string{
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

	// And the desktop build has a Hermes section and no hub by default: its
	// settings file is a temporary one, so the developer's own is never read.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ROOST_HUB", "")
	t.Setenv("ROOST_TOKEN", "")
	t.Setenv("ROOST_HERMES_URL", "")
	t.Setenv("ROOST_HERMES_TOKEN", "")
	cfg := defaultConfig()
	if !cfg.showHermes {
		t.Error("the desktop build has no Hermes section in its settings panel")
	}
	if cfg.settings.Hub.URL != "" {
		t.Errorf("hub = %q, want none on a first run", cfg.settings.Hub.URL)
	}
	if cfg.settings.Hermes.URL != defaultSettings().Hermes.URL {
		t.Errorf("hermes = %q, want the default endpoint", cfg.settings.Hermes.URL)
	}
	if cfg.channel != channelDirectHermes {
		t.Errorf("channel = %v, want the direct Hermes one", cfg.channel)
	}
	if cfg.endpoint != defaultSettings().Hermes.URL {
		t.Errorf("endpoint = %q, want the Hermes URL", cfg.endpoint)
	}
	if _, ok := cfg.src.(*hermesSource); !ok {
		t.Errorf("src = %T, want the direct read", cfg.src)
	}
}
