//go:build js

package main

// The web build's half of the hub's token file (hubtoken.go): it has none.
//
// A browser cannot read the machine the hub runs on — that is the whole reason
// the hub exists (D3: Web/移动端必须经 hub) and the reason the panel is the only
// way a token gets into this build. Returning "not found" here is what keeps the
// guidance free of a button that could never work; the note it already shows
// (connectHubUnauthorized) still names the file for the person who has the hub
// open on another machine.

// hubTokenFromFile is the web build's reader: there is no file to read.
func hubTokenFromFile(settingsPath string) (hubTokenCandidate, bool) {
	return hubTokenCandidate{}, false
}

// hubTokenFile is the web build's path: there is no file, so no path to name.
func hubTokenFile(settingsPath string) string { return "" }
