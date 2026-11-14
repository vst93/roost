package main

// appConfig is what a build hands the app: the Source it starts with, the hub
// settings it remembers, and — on the web, where the hub can change while the
// app runs — how a saved config becomes a new Source.
//
// The desktop build fills only src and hub (see config_desktop.go); the web
// build fills all of it (source_web.go), because a browser has no direct
// database to fall back on.
type appConfig struct {
	// src is the Source the app starts with. nil means "no hub configured
	// yet": the web build's first run, which shows the settings panel.
	src Source
	// hub is what the settings panel opens with.
	hub hubConfig
	// hubPanel shows the Hub button and its panel. Web only: the desktop
	// build's hub comes from ROOST_HUB, which a window cannot usefully edit.
	hubPanel bool
	// connect builds a Source from a saved config. nil means the app cannot
	// reconnect (a fake Source in a test, or the desktop build).
	connect func(hubConfig) (Source, error)
	// save persists a config (localStorage on the web). nil means nothing is
	// persisted.
	save func(hubConfig) error
	// newCwd is where a new session is created. nil means the user's home
	// directory (the desktop rule); the web build returns "" so the hub's
	// adapter picks its own, because a browser has no $HOME.
	newCwd func() string
	// channel is where src's data comes from, for the header's tag (channel.go).
	// channelNone means "ask the Source": channelTag reads it from the Source
	// when the config does not say.
	channel channelKind
}

// webConfig is the web build's wiring, written without build tags so a host
// test can drive the exact same path: the js file only supplies the store
// (hubstore_js.go), and a test supplies a fake one.
//
// Precedence for the hub is resolveHubConfig's: ROOST_HUB / ROOST_TOKEN, then
// link-time defaults, then localStorage (roost.hub / roost.token).
func webConfig(getenv func(string) string, store hubKV) appConfig {
	cfg := resolveHubConfig(getenv, store)
	c := appConfig{
		hub:      cfg,
		hubPanel: true,
		save:     func(c hubConfig) error { return storeHubConfig(store, c) },
		connect: func(c hubConfig) (Source, error) {
			if !c.configured() {
				return nil, errHubIncomplete
			}
			return newHTTPSource(c), nil
		},
		// The hub creates the session, in the directory its own process is in
		// (or the one the hub's adapter defaults to); the browser has no home.
		newCwd: func() string { return "" },
	}
	if cfg.configured() {
		c.src = newHTTPSource(cfg)
		c.channel = channelHub
	}
	return c
}
