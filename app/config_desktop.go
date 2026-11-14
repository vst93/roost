//go:build !js

package main

import "os"

// defaultConfig is the desktop app: the hub when ROOST_HUB is set, and a direct
// connection to the local Hermes service otherwise (M7-H1: no database).
//
// The second branch is every earlier milestone's behaviour, unchanged: no hub
// address, no network, no new failure mode. The first is the M4-H2 opt-in — the
// same HTTP source the web build uses, so a desktop window can be pointed at a
// hub on another machine without a different code path.
func defaultConfig() appConfig {
	cfg := resolveHubConfig(os.Getenv, nil)
	return appConfig{src: desktopSource(cfg), hub: cfg, channel: desktopChannel(cfg)}
}

// desktopChannel is the header's tag for this build's channel (channel.go): a
// hub when ROOST_HUB names one, else the local Hermes service.
func desktopChannel(cfg hubConfig) channelKind {
	if cfg.URL != "" {
		return channelHub
	}
	return channelDirectHermes
}

// desktopSource is the desktop selection rule, factored out so a test can prove
// both branches without a service or a hub (app/selection_test.go).
func desktopSource(cfg hubConfig) Source {
	if cfg.URL == "" {
		// The local service: no hub, but still an official interface (REST + WS)
		// and still loopback-only.
		return &hermesSource{}
	}
	return newHTTPSource(cfg)
}
