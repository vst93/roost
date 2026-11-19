package main

// roost's own settings (M3-H6): the Hermes service the desktop reads directly,
// and the hub both builds can read — each with the token that unlocks it.
//
// Two hard rules decide everything in this file (docs/PRINCIPLES.md 1 and 9):
//
//   - the file is roost's own — ~/.config/roost/settings.json, mode 0600 — and
//     nothing else is written: never the agent's config, never its database;
//   - it is a *connection* record, not a cache. Nothing is stored here to make
//     the window look like it has data while the service is down: the empty
//     state says "connect", it never shows an empty list (docs/M3-H6.md §3).
//
// The shape is the one internal/hermes already reads ({"hermes":{"url","token"}}),
// so roostd and the window share one document:
//
//	{"hermes": {"url": "http://127.0.0.1:9119", "token": "…"},
//	 "hub":    {"url": "http://127.0.0.1:7799",  "token": "…"}}
//
// A missing file is the defaults; a malformed one is the defaults *plus* the
// reason (loadSettings), so a typo opens a window instead of killing it, and the
// next Save rewrites the file.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/i18n"
)

// endpoint is one service's base URL and the credential that unlocks it: the
// Hermes service on this machine (desktop) or a roostd hub (both builds).
//
// The last three fields are the Hermes account + password login (M51-H23) and are
// empty for a hub, which only ever takes a token. They live here rather than in a
// second type because the settings document already has one shape per endpoint,
// and a hub that ignores them writes nothing (omitempty).
type endpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// Auth is the chosen mechanism ("token", "password", or "" = auto).
	Auth string `json:"auth,omitempty"`
	// Username/Password are the `dashboard.basic_auth` credentials. The file is
	// 0600 and this is the only place roost keeps them (D0 rule 1).
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// hubConfig is a hub's endpoint, under the name the hub code has always used
// (hubconfig.go, source_http.go). It is the same type: one document, one shape.
type hubConfig = endpoint

// configured reports whether the config can actually reach a hub. A hub with no
// token answers 401 to everything, so "URL but no token" is not configured: the
// window shows the settings panel instead of a list that can never load.
func (c endpoint) configured() bool { return c.URL != "" && c.Token != "" }

// uiSettings is the preference half of roost's settings document: the theme the
// window opens with (M154-U1) and the language it speaks (M169-U5). Neither is a
// connection, and both live in the same 0600 file so that saving a hub never
// loses the appearance and saving the appearance never loses a token.
type uiSettings struct {
	// Theme is "black", "white" or "gray". "" means the default (black), which
	// is also what an unknown word in a hand-edited file reads as.
	Theme string `json:"theme,omitempty"`
	// Language is "zh" or "en". "" means "no preference": the window then speaks
	// the environment's language ($LC_ALL/$LC_MESSAGES/$LANG). It stays "" on a
	// first run — writing "en" into every new file would claim the person chose
	// it, and would then pin the window against a $LANG that says zh.
	Language string `json:"language,omitempty"`
}

// appSettings is roost's settings document: both endpoints, as saved, and the
// appearance.
type appSettings struct {
	Hermes endpoint   `json:"hermes"`
	Hub    endpoint   `json:"hub"`
	UI     uiSettings `json:"ui,omitempty"`
}

// defaultSettings is the document a first run starts from: the Hermes service on
// its own default port, and no hub (the web build's "Set a hub to continue").
func defaultSettings() appSettings {
	s := appSettings{}
	s.normalize()
	return s
}

// normalize trims what a person typed and applies the defaults: an empty Hermes
// URL is the service's own default port, and an empty hub stays empty (there is
// no default hub to guess). It never fails: an unparsable URL is kept as typed,
// so the field shows the typo and Save reports it.
func (s *appSettings) normalize() {
	s.Hermes.URL = normalizeEndpointURL(s.Hermes.URL)
	if s.Hermes.URL == "" {
		s.Hermes.URL = hermesapi.DefaultURL
	}
	s.Hermes.Token = strings.TrimSpace(s.Hermes.Token)
	s.Hermes.Auth = strings.TrimSpace(s.Hermes.Auth)
	s.Hermes.Username = strings.TrimSpace(s.Hermes.Username)
	// The password is not trimmed: leading and trailing spaces are part of a
	// password, and a service that accepted them at setup must accept them here.
	s.Hub.URL = normalizeHubURL(s.Hub.URL)
	s.Hub.Token = strings.TrimSpace(s.Hub.Token)
	// The theme stays "" when unset (the default): writing "black" into every
	// first-run file would say the person chose it.
	if t := strings.TrimSpace(s.UI.Theme); t != "" {
		s.UI.Theme = string(themeIDFor(t))
	}
	// The language keeps "no preference" as "": an unknown word is the same thing
	// (the environment answers), and a recognized one is normalized to its
	// catalog's id so "zh-CN" in a hand-edited file reads back as "zh".
	if l := strings.TrimSpace(s.UI.Language); l != "" {
		if id, ok := i18n.Parse(l); ok {
			s.UI.Language = string(id)
		} else {
			s.UI.Language = ""
		}
	}
}

// normalizeEndpointURL makes a Hermes URL usable: "127.0.0.1:9122" becomes
// "http://127.0.0.1:9122", a trailing slash is dropped. Unlike the hub, https
// and a path are allowed here (Hermes behind a reverse proxy), so the service's
// own rule is tried first and the hub's plain-HTTP one is the fallback for what
// it refuses.
func normalizeEndpointURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if norm, err := hermesapi.NormalizeURL(raw); err == nil {
		return norm
	}
	return normalizeHubURL(raw)
}

// endpointAddr is a URL's host:port — what a person needs to check when the tag
// looks wrong. A token or a path in the URL is never echoed.
func endpointAddr(raw string) string {
	u, err := url.Parse(normalizeEndpointURL(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	return u.Host
}

// endpointPort is the port a URL listens on, for the start command that names
// the same port the user configured (9119 when the URL says nothing else).
func endpointPort(raw string) string {
	u, err := url.Parse(normalizeEndpointURL(raw))
	if err != nil {
		return "9119"
	}
	if p := u.Port(); p != "" {
		return p
	}
	switch u.Scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return "9119"
}

// The two copyable commands the connect guidance shows. The Hermes one carries a
// placeholder token, never the real one: printing it would put it in a
// screenshot, a scrollback and every bug report (D0 rule 8 — explain, do not
// leak). The port is the one the settings name, so the command starts the
// service where roost is looking.
const (
	hermesStartCommandBase = "HERMES_DASHBOARD_SESSION_TOKEN='<your-token>' hermes serve --skip-build"
	hubStartCommand        = "roostd serve --agent hermes"
)

// hubTokenCommand is the fix for a hub that answered 401 (M148-F6): read the
// token the hub itself wrote. It used to show `roostd serve --agent hermes`,
// which is the fix for "nothing is listening" — advice for a hub that is up and
// answering, which is the one thing a 401 proves it is doing.
//
// path is the token file (hubtoken.go); "" on a build with no disk, and then
// there is no command: a browser cannot read the hub's file, and printing a
// `cat` it cannot run would be a fix that does nothing.
func hubTokenCommand(path string) string {
	if path == "" {
		return ""
	}
	return "cat " + path
}

// hermesStartCommand is the command that brings the Hermes service up on the
// port the endpoint points at.
func hermesStartCommand(rawURL string) string {
	if port := endpointPort(rawURL); port != "9119" {
		return hermesStartCommandBase + " --port " + port
	}
	return hermesStartCommandBase
}

// The two authentication modes the Hermes section offers, in picker order
// (M51-H23). The strings are internal/hermes' own, so nothing translates a value
// on the way to the service.
const (
	authModeToken    = hermesapi.AuthToken
	authModePassword = hermesapi.AuthPassword
)

// authModeIndex maps a settings value onto the picker's index. "auto" (and
// anything unknown, which the loader already refused) shows as Token: that is
// what an endpoint with no explicit choice has always meant, and it keeps a
// hand-written file from opening the panel on a mode it never selected.
func authModeIndex(mode string) int {
	if norm, err := hermesapi.NormalizeAuthMode(mode); err == nil && norm == authModePassword {
		return 1
	}
	return 0
}

// authModeAt is the inverse: the picker's index as a settings value.
func authModeAt(i int) string {
	if i == 1 {
		return authModePassword
	}
	return authModeToken
}

// hermesConfig is an endpoint as the transport wants it: the URL, the chosen
// mechanism, and the credential that mechanism needs. It is the one conversion
// the panel, the desktop source and the probe share, so they cannot disagree
// about which field is the credential.
func hermesConfig(c endpoint) hermesapi.Config {
	return hermesapi.Config{
		URL:      c.URL,
		Token:    strings.TrimSpace(c.Token),
		AuthMode: strings.TrimSpace(c.Auth),
		Username: strings.TrimSpace(c.Username),
		Password: c.Password,
	}
}

// settingsMode is the mode roost's settings file is written with: it carries
// tokens, so only its owner reads it.
const settingsMode os.FileMode = 0o600

// settingsDirMode is the mode of roost's own directory under the user's config
// dir (nothing else lives there).
const settingsDirMode os.FileMode = 0o700

// loadSettings reads roost's settings from path.
//
// A missing file is not an error: that is "not configured yet", and the defaults
// (Hermes on 9119, no hub) are what a first run uses. A malformed file is not
// fatal either — the defaults are returned with the reason, because refusing to
// start over a typo would be worse than saying so and letting the next Save
// rewrite it. An empty path (no user config dir) is the defaults.
func loadSettings(path string) (appSettings, error) {
	if path == "" {
		return defaultSettings(), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultSettings(), nil
		}
		return defaultSettings(), fmt.Errorf("settings: read %s: %w", path, err)
	}
	var s appSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		return defaultSettings(), fmt.Errorf("settings: %s is not valid JSON: %v", path, err)
	}
	s.normalize()
	return s, nil
}

// saveSettings writes the document, 0600, atomically.
//
// The write goes to a temporary file beside the target and is renamed over it:
// a crash half way through must not leave a truncated file (it holds tokens, and
// the next start would read it as "not configured"). The mode is set on the
// temporary file *and* on the target, so a settings file that already existed
// with a wider mode does not keep it.
func saveSettings(path string, s appSettings) error {
	if path == "" {
		return errors.New("settings: no settings path")
	}
	s.normalize()
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: encode: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, settingsDirMode); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // gone already once the rename worked
	if err := tmp.Chmod(settingsMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("settings: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("settings: write %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("settings: write %s: %w", name, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if err := os.Chmod(path, settingsMode); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return nil
}
