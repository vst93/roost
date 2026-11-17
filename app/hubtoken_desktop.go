//go:build !js

package main

// The desktop half of the hub's token file (hubtoken.go): reading it.
//
// The path is derived from roost's own settings path rather than computed from
// os.UserConfigDir a second time, so there is one notion of "roost's directory"
// in this build: internal/hub.DefaultTokenPath and hermesapi.DefaultSettingsPath
// both hang off the same config dir, and settings.json's sibling is the token.
// A test passes a temp path and gets the same rule (`hubtoken_test.go`).

import (
	"os"
	"path/filepath"
	"strings"
)

// hubTokenFileName is what `roostd serve` calls its default token file
// (internal/hub/token.go).
const hubTokenFileName = "token"

// hubTokenFromFile reads the hub's default token file.
//
// It returns false for every way of not having one: no settings path (no config
// dir), no file, an unreadable file, a directory, an empty file. None of those is
// an error the window should announce — the guidance already says the token is
// wrong and where to look; this is only the case where roost can save the reader
// the trip.
//
// The trailing newline an editor adds is trimmed, exactly as readTokenFile does
// on the hub's side (internal/hub/token.go), so a token that works for `roostd`
// also works here.
func hubTokenFromFile(settingsPath string) (hubTokenCandidate, bool) {
	path := hubTokenFile(settingsPath)
	if path == "" {
		return hubTokenCandidate{}, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return hubTokenCandidate{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return hubTokenCandidate{}, false
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return hubTokenCandidate{}, false
	}
	return hubTokenCandidate{Path: path, Token: token}, true
}

// hubTokenFile is the path the hub's token lives at, without reading it: the
// guidance names it (M148-F6), and a file that is not there yet still has a
// path worth printing. "" when there is no settings path, i.e. no config dir.
func hubTokenFile(settingsPath string) string {
	if settingsPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(settingsPath), hubTokenFileName)
}
