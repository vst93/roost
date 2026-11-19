package main

// appConfig is what a build hands the app: the Source it starts with, the
// settings it opens the panel on, and — because both builds can point at another
// service while the window runs — how a saved endpoint becomes a new Source.
//
// The desktop build fills all of it (config_desktop.go): a Hermes endpoint and a
// hub, the file they are saved in, and the two connections they name. The web
// build fills the hub half only (source_web.go): a browser cannot reach a
// loopback service, so its panel has no Hermes section to offer.
type appConfig struct {
	// src is the Source the app starts with. nil means "no hub configured yet":
	// the web build's first run, which says so in the main area.
	src Source
	// settings is what the settings panel opens with, and what a Save updates.
	settings appSettings
	// showHermes shows the panel's Hermes section (desktop only).
	showHermes bool
	// connectHermes builds the Source a saved Hermes endpoint names. nil on the
	// web (no section, no connection), and in a test that mounts a fixed Source.
	connectHermes func(endpoint) (Source, error)
	// connectHub builds the Source a saved hub names. nil means the app cannot
	// reconnect (a test's fake Source).
	connectHub func(endpoint) (Source, error)
	// saveSettings persists the whole document (the settings file on the
	// desktop, localStorage on the web). nil means nothing is persisted.
	saveSettings func(appSettings) error
	// newCwd is where a new session is created. nil means the user's home
	// directory (the desktop rule); the web build returns "" so the hub's
	// adapter picks its own, because a browser has no $HOME.
	newCwd func() string
	// settingsPath is where the settings document lives (the desktop's file
	// under the user's config dir; "" on the web, which has no disk). The hub's
	// default token file is its sibling, and that is the file the connect
	// guidance may offer to take a rejected token from (hubtoken.go, M18-H9).
	settingsPath string
	// channel is where src's data comes from, for the header's tag (channel.go).
	// channelNone means "ask the Source".
	channel channelKind
	// endpoint is the address the tag names: the hub's URL, or the Hermes
	// service's. A URL with a token in it is never shown — channelLabel keeps
	// the host:port only.
	endpoint string
}

// webConfig is the web build's wiring, written without build tags so a host
// test can drive the exact same path: the js file only supplies the store
// (hubstore_js.go), and a test supplies a fake one.
//
// Precedence for the hub is resolveHubConfig's: ROOST_HUB / ROOST_TOKEN, then
// link-time defaults, then localStorage (roost.hub / roost.token). The Hermes
// section does not exist here, so nothing about Hermes is stored: the browser
// has no socket to a loopback service and no business remembering a token for
// one.
func webConfig(getenv func(string) string, store hubKV) appConfig {
	cfg := resolveHubConfig(getenv, store)
	c := appConfig{
		settings: appSettings{
			Hermes: defaultSettings().Hermes,
			Hub:    cfg,
			// M154-U1: the browser's saved appearance. The store is the same
			// localStorage the hub uses; the desktop's is its settings file.
			UI: uiSettings{Theme: loadStoredTheme(store)},
		},
		showHermes: false,
		saveSettings: func(a appSettings) error {
			// The theme is the appearance, not the hub: it is saved here too so
			// that one Save path serves both builds (main.go's effect).
			if err := storeTheme(store, themeIDFor(a.UI.Theme)); err != nil {
				return err
			}
			return storeHubConfig(store, a.Hub)
		},
		connectHub: func(hub endpoint) (Source, error) {
			if !hub.configured() {
				return nil, errHubIncomplete()
			}
			return newHTTPSource(hub), nil
		},
		// The hub creates the session, in the directory its own process is in
		// (or the one the hub's adapter defaults to); the browser has no home.
		newCwd: func() string { return "" },
	}
	if cfg.configured() {
		c.src = newHTTPSource(cfg)
		c.channel = channelHub
		c.endpoint = cfg.URL
	}
	return c
}
