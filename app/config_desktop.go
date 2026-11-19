//go:build !js

package main

// The desktop half of M3-H6's settings: roost's own file under the user's config
// dir (~/.config/roost/settings.json on Linux), mode 0600, and the store that
// puts the hub in it.
//
// Nothing else is written. Not the agent's config, not its database, not a
// shell rc (docs/PRINCIPLES.md rule 1): the file below is roost's, it holds two
// endpoints and their tokens, and deleting it leaves the machine exactly as it
// was before roost was installed.

import (
	"errors"
	"log"
	"os"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/i18n"
)

// defaultSettingsPath is ~/.config/roost/settings.json, via os.UserConfigDir.
// "" when the config dir cannot be resolved (no $HOME): the window then runs on
// the defaults and says so, instead of writing somewhere unexpected.
func defaultSettingsPath() string {
	path, err := hermesapi.DefaultSettingsPath()
	if err != nil {
		log.Printf("roost: %v (settings will not be saved)", err)
		return ""
	}
	return path
}

// settingsStore is the desktop's hub store: the same two keys the web keeps in
// localStorage, kept in roost's settings file. It is what makes the desktop's
// precedence identical to the web's (resolveHubConfig) — ROOST_HUB still wins
// over the file, and the file wins over nothing.
//
// Every write is a read-modify-write of the whole document, so saving the hub
// never loses the Hermes endpoint beside it.
type settingsStore struct{ path string }

func (s settingsStore) Get(key string) string {
	cfg, err := loadSettings(s.path)
	if err != nil {
		// A malformed file is the defaults (loadSettings) — and the reason is
		// already logged when the window starts.
		return ""
	}
	switch key {
	case hubURLKey:
		return cfg.Hub.URL
	case hubTokenKey:
		return cfg.Hub.Token
	}
	return ""
}

func (s settingsStore) Set(key, value string) error {
	cfg, _ := loadSettings(s.path) // a broken file is replaced, not fatal
	switch key {
	case hubURLKey:
		cfg.Hub.URL = normalizeHubURL(value)
	case hubTokenKey:
		cfg.Hub.Token = value
	default:
		return nil
	}
	return saveSettings(s.path, cfg)
}

// defaultConfig is the desktop build's wiring: the settings file is the store,
// and each section's Save builds its own Source, so a Save reconnects without
// restarting the app.
func defaultConfig() appConfig {
	path := defaultSettingsPath()

	// The settings the window opens with: the file, then the environment over
	// it — the same order roostd uses (internal/hermes.LoadConfigFrom), so the
	// panel and `roostd connect` cannot disagree about which service is meant.
	var store hubKV
	if path != "" {
		store = settingsStore{path: path}
	}
	s, err := loadSettings(path)
	if err != nil {
		log.Printf("roost: %v (opening on the defaults)", err)
	}
	if h, err := hermesapi.LoadConfigFrom("", "", os.Getenv, path); err == nil {
		s.Hermes = endpoint{
			URL: h.URL, Token: h.Token, Auth: h.AuthMode,
			Username: h.Username, Password: h.Password,
		}
	}
	// The hub: $ROOST_HUB/$ROOST_TOKEN, then a link-time default, then the file.
	s.Hub = resolveHubConfig(os.Getenv, store)

	cfg := appConfig{
		settings:     s,
		showHermes:   true,
		settingsPath: path,
		src:          desktopSource(s.Hermes, s.Hub),
		channel:      desktopChannel(s.Hub),
		endpoint:     desktopEndpoint(s.Hermes, s.Hub),
		connectHermes: func(c endpoint) (Source, error) {
			// A fresh source each time: the adapter owns one supervised
			// connection, and a new endpoint is a new connection.
			hc := hermesConfig(c)
			return &hermesSource{cfg: &hc}, nil
		},
		connectHub: func(c endpoint) (Source, error) {
			if !c.configured() {
				return nil, errHubIncomplete()
			}
			return newHTTPSource(c), nil
		},
		saveSettings: func(a appSettings) error {
			if path == "" {
				return errors.New(i18n.S(i18n.KeyNoConfigDirectory))
			}
			return saveSettings(path, a)
		},
	}
	return cfg
}

// desktopChannel is the header's tag for this build's channel (channel.go): a
// hub when one is configured, else the local Hermes service.
func desktopChannel(hub endpoint) channelKind {
	if hub.URL != "" {
		return channelHub
	}
	return channelDirectHermes
}

// desktopEndpoint is the URL the tag names: the hub's when there is one, else
// the Hermes service's.
func desktopEndpoint(hermes, hub endpoint) string {
	if hub.URL != "" {
		return hub.URL
	}
	return hermes.URL
}

// desktopSource is the desktop selection rule, factored out so a test can prove
// both branches without a service or a hub (app/selection_test.go).
func desktopSource(hermes, hub endpoint) Source {
	if hub.URL == "" {
		// The local service: no hub, but still an official interface (REST + WS)
		// and still loopback-only.
		hc := hermesConfig(hermes)
		return &hermesSource{cfg: &hc}
	}
	return newHTTPSource(hub)
}
