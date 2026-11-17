package main

// The hub's token, when this machine can read it (M18-H9).
//
// `roostd serve` keeps its bearer token in ~/.config/roost/token: the file it
// generates on first run, reads on every later one, and rewrites when
// `roostd token rotate` runs (M15-H6). A window whose hub then answers 401 is in
// the one state where the fix is already on disk — and until now the guidance
// could only tell the reader which file to open, copy from and paste out of
// (M15-H6's blind spot: "app 不会自动跟进新 token").
//
// What this adds is a third way out of that guidance: a button that takes the
// token the hub itself wrote. Two rules shape it.
//
//   - It is a button, never an automatic retry with a credential nobody chose.
//     Silently adopting a token would be roost changing the user's configuration
//     behind their back (docs/PRINCIPLES.md rule 1). Pressing a button whose
//     caption names the file is not: it is the user deciding, with the file in
//     front of them.
//   - It reads roost's own file and nothing else. No agent config, no database
//     (rule 9). The web build cannot read anything at all and never shows the
//     button (hubtoken_js.go): a browser has no access to the hub's disk, and
//     pretending otherwise would be a lie in the panel's words.
//
// The decision itself — "is there a token, and is it the one we just tried?" — is
// here, apart from the reading, so a test can pin it against a temp directory
// without a hub (`hubtoken_test.go`).

import "strings"

// hubTokenCandidate is what a platform reader found: the file and its token.
type hubTokenCandidate struct {
	Path  string
	Token string
}

// hubTokenHint is the guidance's knowledge about the hub's token file in one
// value: the file, its token, whether it is usable, and whether it is the very
// token the hub refused.
//
// Same is the interesting field. A rotated hub refused the old token and wrote a
// new one; but a hub started with --token / --token-file / $ROOST_TOKEN refused
// the file's token, and then offering to "use the file" would loop: adopt, 401,
// offer again. So Same is said out loud instead (`hubTokenSameNote`), and the
// button is not drawn.
type hubTokenHint struct {
	Path  string
	Token string
	Found bool
	Same  bool
}

// hubTokenHintFor pairs what the panel is configured with against what the hub's
// token file holds. ok is the reader's second answer: false means no file, no
// permission, or nothing in it — all three are "no hint", not an error, because
// the guidance already has a sentence for that case.
func hubTokenHintFor(configured string, c hubTokenCandidate, ok bool) hubTokenHint {
	if !ok {
		return hubTokenHint{}
	}
	token := strings.TrimSpace(c.Token)
	if token == "" {
		return hubTokenHint{}
	}
	return hubTokenHint{
		Path:  c.Path,
		Token: token,
		Found: true,
		Same:  strings.TrimSpace(configured) == token,
	}
}

// adoptable reports whether the guidance should offer to take the file's token.
func (h hubTokenHint) adoptable() bool { return h.Found && !h.Same && h.Token != "" }

// stale reports whether the file holds the token the hub already refused: the
// hub was started with something else, and only the machine's owner can know
// which.
func (h hubTokenHint) stale() bool { return h.Found && h.Same }

// hubTokenPath is where the hub's default token file lives for this build: the
// sibling of roost's own settings file (hubtoken_desktop.go). "" on the web,
// which has no disk to read (hubtoken_js.go) — and then the guidance has no
// command to show for a rejected token, because there is nothing it could say.
func hubTokenPath(settingsPath string) string {
	return hubTokenFile(settingsPath)
}
