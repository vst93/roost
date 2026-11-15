package main

import (
	"errors"
	"strings"
)

// hubConfig (settings.go) is where the hub is and the token that unlocks it: the
// one thing the HTTP source needs (docs/M4-H1.md §2) and one of the two
// endpoints the settings panel edits. It is an `endpoint`, so the settings file
// and the hub config are one shape.

// hubKV is a two-key store for the hub settings: localStorage on the web, and —
// from M3-H6 — roost's own settings file on the desktop (settings_desktop.go).
// A nil store means "nothing is persisted": a test's fake, or a build whose
// config dir cannot be resolved.
type hubKV interface {
	Get(key string) string
	Set(key, value string) error
}

// The localStorage keys the web build reads and writes. The M4-H2 spec fixes
// them, because the coordinator's browser automation types them.
const (
	hubURLKey   = "roost.hub"
	hubTokenKey = "roost.token"
)

// errHubIncomplete is the settings panel's Save error: a hub needs both halves.
var errHubIncomplete = errors.New("hub: both the URL and the token are required")

// linkHubURL and linkHubToken are compile-time defaults, set at build time:
//
//	go build -ldflags '-X main.linkHubURL=http://127.0.0.1:7799 -X main.linkHubToken=…'
//
// They sit between the runtime environment and localStorage in the precedence
// below, so a build can be pointed at a hub without the user typing anything,
// and a user's saved values still win over nothing (an unset link default).
var (
	linkHubURL   string
	linkHubToken string
)

// resolveHubConfig is the whole precedence rule, in one place:
//
//	ROOST_HUB / ROOST_TOKEN (runtime env)
//	→ link-time defaults (-ldflags -X)
//	→ the store (localStorage on the web; nil on the desktop)
//
// The environment wins over the store so a `ROOST_HUB=… roost` run overrides
// what the page remembers, which is what makes the acceptance check and a
// one-off probe reproducible. Values are trimmed; an empty one counts as unset.
func resolveHubConfig(getenv func(string) string, store hubKV) hubConfig {
	c := hubConfig{
		URL:   strings.TrimSpace(getenv("ROOST_HUB")),
		Token: strings.TrimSpace(getenv("ROOST_TOKEN")),
	}
	if c.URL == "" {
		c.URL = strings.TrimSpace(linkHubURL)
	}
	if c.Token == "" {
		c.Token = strings.TrimSpace(linkHubToken)
	}
	if store != nil {
		if c.URL == "" {
			c.URL = strings.TrimSpace(store.Get(hubURLKey))
		}
		if c.Token == "" {
			c.Token = strings.TrimSpace(store.Get(hubTokenKey))
		}
	}
	c.URL = normalizeHubURL(c.URL)
	return c
}

// storeHubConfig persists a config in the store. A nil store is not an error:
// the desktop build keeps its hub in the environment only.
func storeHubConfig(store hubKV, c hubConfig) error {
	if store == nil {
		return nil
	}
	if err := store.Set(hubURLKey, c.URL); err != nil {
		return err
	}
	return store.Set(hubTokenKey, c.Token)
}

// normalizeHubURL makes what a person types usable: "127.0.0.1:7799" becomes
// "http://127.0.0.1:7799" (plain HTTP is the only transport the hub speaks),
// and a trailing slash is dropped so paths do not double up.
func normalizeHubURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	if len(raw) > len("https://") && strings.HasSuffix(raw, "/") {
		raw = strings.TrimSuffix(raw, "/")
	}
	return raw
}
