//go:build !js

package main

// M18-H9: the connect guidance's third way out of a rejected hub token.
//
// Three things are pinned here, smallest first:
//
//	hubTokenFromFile      the reading rule (a temp dir, never the real
//	                      ~/.config/roost: this test must not depend on whether
//	                      the machine running it happens to have a hub token)
//	hubTokenHintFor       the decision (usable? the same token we already tried?)
//	the app               the two shapes on screen, and that pressing the button
//	                      is what writes the token — nothing writes it on its own

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/hub"
	"github.com/vst93/roost/internal/i18n"
)

// TestHubTokenFromFile is the reading rule: roost's own token file, newline
// trimmed, and every way of not having one answering "no hint" rather than an
// error (the guidance already has a sentence for "the token is wrong").
func TestHubTokenFromFile(t *testing.T) {
	write := func(t *testing.T, name, content string) string {
		t.Helper()
		dir := t.TempDir()
		this := filepath.Join(dir, name)
		if err := os.WriteFile(this, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", this, err)
		}
		return filepath.Join(dir, "settings.json") // the sibling relation
	}

	t.Run("editor newline is trimmed", func(t *testing.T) {
		settings := write(t, hubTokenFileName, "tok-123\n")
		got, ok := hubTokenFromFile(settings)
		if !ok {
			t.Fatalf("hubTokenFromFile = not found, want the token")
		}
		if got.Token != "tok-123" {
			t.Errorf("token = %q, want the trimmed one", got.Token)
		}
		if want := filepath.Join(filepath.Dir(settings), hubTokenFileName); got.Path != want {
			t.Errorf("path = %q, want %q", got.Path, want)
		}
	})

	t.Run("no file", func(t *testing.T) {
		dir := t.TempDir()
		if _, ok := hubTokenFromFile(filepath.Join(dir, "settings.json")); ok {
			t.Errorf("found a token where there is no file")
		}
	})

	t.Run("empty and blank files", func(t *testing.T) {
		for _, content := range []string{"", "\n", "   \n\t\n"} {
			if _, ok := hubTokenFromFile(write(t, hubTokenFileName, content)); ok {
				t.Errorf("%q counted as a token", content)
			}
		}
	})

	t.Run("a directory named token", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, hubTokenFileName), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if _, ok := hubTokenFromFile(filepath.Join(dir, "settings.json")); ok {
			t.Errorf("a directory counted as a token file")
		}
	})

	t.Run("no config dir", func(t *testing.T) {
		// The desktop build with no $HOME: no settings path, nothing to derive.
		if _, ok := hubTokenFromFile(""); ok {
			t.Errorf("found a token with no settings path")
		}
	})
}

// TestHubTokenHintFor is the decision. Same is what keeps the button honest: a
// hub started with --token/--token-file/$ROOST_TOKEN refused the file's token,
// and adopting it again would be the same 401 in a loop.
func TestHubTokenHintFor(t *testing.T) {
	file := hubTokenCandidate{Path: "/home/u/.config/roost/token", Token: "new"}

	if h := hubTokenHintFor("stale", file, true); !h.adoptable() || h.stale() || h.Token != "new" || h.Path != file.Path {
		t.Errorf("different token: hint = %+v, want adoptable", h)
	}
	if h := hubTokenHintFor("new", file, true); h.adoptable() || !h.stale() {
		t.Errorf("the refused token again: hint = %+v, want stale and not adoptable", h)
	}
	// Whitespace is not a difference: both sides are trimmed where they enter.
	if h := hubTokenHintFor(" new\n", file, true); !h.stale() {
		t.Errorf("whitespace made the same token look different: %+v", h)
	}
	if h := hubTokenHintFor("stale", hubTokenCandidate{}, false); h.Found || h.adoptable() || h.stale() {
		t.Errorf("no file: hint = %+v, want none", h)
	}
	// A token that is only whitespace is no token at all, even if the reader said
	// otherwise (the reader trims too — this is the second lock on the same door).
	if h := hubTokenHintFor("stale", hubTokenCandidate{Token: "  \n"}, true); h.Found {
		t.Errorf("blank token: hint = %+v, want none", h)
	}
}

// TestHubTokenHintOnlyForHubRefusal pins the four states that must not read the
// file: a direct Hermes endpoint (its token is the environment's, PRINCIPLES
// rule 1 keeps roost out of it), a hub that said something other than 401, no
// hub configured at all, and a build with no settings path.
func TestHubTokenHintOnlyForHubRefusal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, hubTokenFileName), []byte("tok\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	settings := filepath.Join(dir, "settings.json")
	base := func(kind channelKind, st connState) *state {
		s := &state{
			tokenHint:    signal.New(hubTokenHint{}),
			settingsPath: settings,
			curKind:      kind,
			cur:          appSettings{Hub: endpoint{URL: "http://127.0.0.1:7799", Token: "stale"}},
		}
		return s
	}
	if h := base(channelHub, connUnauthorized).hubTokenHintNow(connUnauthorized); !h.adoptable() {
		t.Errorf("hub + 401: hint = %+v, want adoptable", h)
	}
	if h := base(channelDirectHermes, connUnauthorized).hubTokenHintNow(connUnauthorized); h.Found {
		t.Errorf("direct Hermes: hint = %+v, want none", h)
	}
	if h := base(channelHub, connFailed).hubTokenHintNow(connFailed); h.Found {
		t.Errorf("hub 500: hint = %+v, want none", h)
	}
	if h := base(channelHub, connUnreachable).hubTokenHintNow(connUnreachable); h.Found {
		t.Errorf("nothing listening: hint = %+v, want none", h)
	}
	noURL := base(channelHub, connUnauthorized)
	noURL.cur.Hub = endpoint{}
	if h := noURL.hubTokenHintNow(connUnauthorized); h.Found {
		t.Errorf("no hub URL: hint = %+v, want none", h)
	}
	noDisk := base(channelHub, connUnauthorized)
	noDisk.settingsPath = ""
	if h := noDisk.hubTokenHintNow(connUnauthorized); h.Found {
		t.Errorf("no settings path: hint = %+v, want none", h)
	}
}

// hubTokenFixture is a temp config dir holding roost's settings path and a token
// file with content, and the app config that points at a hub refusing "stale".
func hubTokenFixture(t *testing.T, tokenContent string) (appConfig, string, *appSettings) {
	t.Helper()
	server := newHubServer(t, hubFixture(), "tok") // the hub's real token is "tok"
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, hubTokenFileName)
	if tokenContent != "" {
		if err := os.WriteFile(tokenPath, []byte(tokenContent), 0o600); err != nil {
			t.Fatalf("write token: %v", err)
		}
	}
	saved := &appSettings{}
	cfg := appConfig{
		src:          newHTTPSource(hubConfig{URL: server.URL, Token: "stale"}),
		settings:     appSettings{Hermes: defaultSettings().Hermes, Hub: endpoint{URL: server.URL, Token: "stale"}},
		channel:      channelHub,
		endpoint:     server.URL,
		settingsPath: filepath.Join(dir, "settings.json"),
		connectHub: func(e endpoint) (Source, error) {
			return newHTTPSource(hubConfig{URL: e.URL, Token: e.Token}), nil
		},
		saveSettings: func(a appSettings) error {
			*saved = a
			return nil
		},
	}
	return cfg, tokenPath, saved
}

// TestAppOffersHubTokenAfterRotation is the case M15-H6 left open: `roostd token
// rotate` rewrote ~/.config/roost/token, the window's hub now answers 401, and
// the fix is on the disc. The guidance offers it, names the file, and takes it
// only when pressed.
func TestAppOffersHubTokenAfterRotation(t *testing.T) {
	// The newline matters: this is what the file looks like after an editor, and
	// an untrimmed token would 401 exactly like the stale one.
	cfg, tokenPath, saved := hubTokenFixture(t, "tok\n")
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(connectHubTitle)
	a.Expect(connectHubUnauthorized, useHubTokenLabel, i18n.Sf(i18n.KeyHubTokenCaption, tokenPath))
	a.ExpectNo(hubTokenSameNote, "0 sessions")
	// Nothing was adopted on its own: a credential the user did not choose is a
	// configuration change behind their back (PRINCIPLES rule 1).
	if saved.Hub.Token != "" {
		t.Fatalf("a token was written before any press: %+v", *saved)
	}

	a.Tap(useHubTokenLabel)
	a.WaitFor("2 sessions") // the list, i.e. the adopted token was accepted
	if saved.Hub.Token != "tok" {
		t.Errorf("saved token = %q, want the file's", saved.Hub.Token)
	}
	if got := saved.Hub.URL; got != normalizeHubURL(cfg.endpoint) {
		t.Errorf("saved URL = %q, want the endpoint unchanged", got)
	}
}

// TestAppSaysWhenTheTokenFileIsTheRefusedOne is the other shape: the hub was
// started with --token / --token-file / $ROOST_TOKEN, so the file holds the token
// it already refused. Offering it would be a loop, so the guidance says why
// instead — and still offers nothing that could not work.
func TestAppSaysWhenTheTokenFileIsTheRefusedOne(t *testing.T) {
	cfg, _, saved := hubTokenFixture(t, "stale")
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(connectHubTitle)
	a.Expect(connectHubUnauthorized, hubTokenSameNote)
	a.ExpectNo(useHubTokenLabel)
	if saved.Hub.Token != "" {
		t.Errorf("settings were written for a refused token: %+v", *saved)
	}
}

// TestAppOffersNothingWithoutATokenFile is the plain 401 of a machine that has
// never run `roostd serve`: no button, no sentence, just the guide it always had.
func TestAppOffersNothingWithoutATokenFile(t *testing.T) {
	cfg, _, _ := hubTokenFixture(t, "")
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))

	a.WaitFor(connectHubTitle)
	a.Expect(connectHubUnauthorized)
	a.ExpectNo(useHubTokenLabel, hubTokenSameNote)
}

// TestHubTokenFileIsWhereRoostdKeepsIt pins the one thing this file guesses: that
// the hub's default token file is a sibling of roost's settings document.
//
// roostd derives that path from os.UserConfigDir (internal/hub.DefaultTokenPath)
// and the guidance derives it from settings.json's directory, so the two agree
// only as long as neither moves. If that ever stops being true the button would
// point at a file that is not there — silently, since a missing file is "no
// hint". This test is what turns that into a failure.
func TestHubTokenFileIsWhereRoostdKeepsIt(t *testing.T) {
	hubPath, err := hub.DefaultTokenPath()
	if err != nil {
		t.Skipf("no config dir on this machine: %v", err)
	}
	settingsPath, err := hermesapi.DefaultSettingsPath()
	if err != nil {
		t.Skipf("no config dir on this machine: %v", err)
	}
	got := filepath.Join(filepath.Dir(settingsPath), hubTokenFileName)
	if got != hubPath {
		t.Errorf("guidance looks in %q, roostd keeps it in %q", got, hubPath)
	}
}
