// Package hermes is the transport layer for Hermes' *official service API*:
// the REST surface (`/api/*`) and the JSON-RPC 2.0 WebSocket (`/api/ws`) that
// `hermes serve` exposes. It speaks to a running service, never to Hermes'
// internals.
//
// Hard rules for this package (docs/PRINCIPLES.md rule 9, M7-H1):
//   - it never opens the agent's private SQLite session store, or any other
//     internal file: the schema and its SQL are not part of the contract;
//   - there is no "read-only fallback": when the service is unreachable the
//     caller gets an UnreachableError carrying one copyable start command, and
//     the user decides whether to run it;
//   - nothing is written to the user's Hermes config: the only file this
//     package reads is roost's own `~/.config/roost/settings.json` (0600).
//
// The frame shapes here were verified against Hermes 0.23.1 on 2026-11-14; the
// raw frames are recorded in docs/M7-H1.md §2.
package hermes

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// DefaultURL is where `hermes serve` listens when no port is given (loopback
// only, token auth on the loopback peer).
const DefaultURL = "http://127.0.0.1:9119"

// Environment variables consulted after the explicit flags.
const (
	URLEnv   = "ROOST_HERMES_URL"
	TokenEnv = "ROOST_HERMES_TOKEN"
)

// SettingsRelPath is where roost's own settings live, relative to the user
// config dir (~/.config on Linux, ~/Library/Application Support on macOS,
// %AppData% on Windows — os.UserConfigDir decides).
const SettingsRelPath = "roost/settings.json"

// Config is a resolved Hermes service endpoint. The *Source fields say which
// layer produced each value; they are for diagnostics (printed as
// "url: http://127.0.0.1:9120 (flag)") and never contain the token itself.
type Config struct {
	URL   string
	Token string

	URLSource   string // "--hermes-url", "env ROOST_HERMES_URL", "settings <path>", "default"
	TokenSource string // "--hermes-token", "env ROOST_HERMES_TOKEN", "settings <path>", "none"

	// SettingsPath is the settings file that was consulted ("" when the user
	// config dir could not be resolved).
	SettingsPath string
}

// LoadConfig resolves the endpoint from the documented precedence:
//
//	--hermes-url / --hermes-token
//	$ROOST_HERMES_URL / $ROOST_HERMES_TOKEN
//	~/.config/roost/settings.json  {"hermes": {"url": …, "token": …}}
//	http://127.0.0.1:9119
func LoadConfig(flagURL, flagToken string) (Config, error) {
	path, err := DefaultSettingsPath()
	if err != nil {
		path = "" // not fatal: flags and env still work
	}
	return LoadConfigFrom(flagURL, flagToken, os.Getenv, path)
}

// LoadConfigFrom is LoadConfig with the environment and the settings path
// injected, so a test never reads the developer's real settings.
func LoadConfigFrom(flagURL, flagToken string, getenv func(string) string, settingsPath string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	var settings settingsFile
	if settingsPath != "" {
		s, err := readSettings(settingsPath)
		if err != nil {
			return Config{}, err
		}
		settings = s
	}

	cfg := Config{SettingsPath: settingsPath}

	switch {
	case strings.TrimSpace(flagURL) != "":
		cfg.URL, cfg.URLSource = flagURL, "--hermes-url"
	case strings.TrimSpace(getenv(URLEnv)) != "":
		cfg.URL, cfg.URLSource = getenv(URLEnv), "env "+URLEnv
	case settings.URL() != "":
		cfg.URL, cfg.URLSource = settings.URL(), "settings "+settingsPath
	default:
		cfg.URL, cfg.URLSource = DefaultURL, "default"
	}
	norm, err := NormalizeURL(cfg.URL)
	if err != nil {
		return Config{}, fmt.Errorf("hermes: %s: %w", cfg.URLSource, err)
	}
	cfg.URL = norm

	switch {
	case strings.TrimSpace(flagToken) != "":
		cfg.Token, cfg.TokenSource = strings.TrimSpace(flagToken), "--hermes-token"
	case strings.TrimSpace(getenv(TokenEnv)) != "":
		cfg.Token, cfg.TokenSource = strings.TrimSpace(getenv(TokenEnv)), "env "+TokenEnv
	case settings.Token() != "":
		cfg.Token, cfg.TokenSource = settings.Token(), "settings "+settingsPath
	default:
		cfg.TokenSource = "none"
	}
	return cfg, nil
}

// NormalizeURL accepts "127.0.0.1:9120", "http://host:port/" and "https://…"
// and returns a base URL with no trailing slash. Anything that is not http(s)
// is refused: a ws:// URL is derived from the base, never configured directly.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q (want http or https)", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%q has no host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q must not carry a query or fragment", raw)
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

// Port is the port the endpoint listens on (9119 when the URL omits one), used
// to build a start command that names the same port the user configured.
func (c Config) Port() string {
	u, err := url.Parse(c.URL)
	if err != nil {
		return "9119"
	}
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// IsLoopback reports whether the endpoint is on this machine. A non-loopback
// service needs a password/ticket flow (docs/HERMES-API.md §3), which roost
// does not implement yet, so the adapter says so instead of failing obscurely.
func (c Config) IsLoopback() bool {
	u, err := url.Parse(c.URL)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	// net.ParseIP without the net import: keep this file dependency-light.
	return strings.HasPrefix(host, "127.") || host == "::1" || host == "[::1]"
}

// settingsFile is roost's own settings document. Both shapes are accepted so a
// hand-written file is as valid as one roost wrote:
//
//	{"hermes": {"url": "http://127.0.0.1:9120", "token": "…"}}
//	{"hermes_url": "…", "hermes_token": "…"}
type settingsFile struct {
	Hermes struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"hermes"`
	HermesURL   string `json:"hermes_url"`
	HermesToken string `json:"hermes_token"`
}

func (s settingsFile) URL() string {
	if v := strings.TrimSpace(s.Hermes.URL); v != "" {
		return v
	}
	return strings.TrimSpace(s.HermesURL)
}

func (s settingsFile) Token() string {
	if v := strings.TrimSpace(s.Hermes.Token); v != "" {
		return v
	}
	return strings.TrimSpace(s.HermesToken)
}

// readSettings reads the settings file. A missing file is not an error (that is
// simply "not configured yet"); a malformed one is, because silently ignoring a
// typo would leave the user staring at a connection error about the default
// port.
func readSettings(path string) (settingsFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settingsFile{}, nil
		}
		return settingsFile{}, fmt.Errorf("hermes: read %s: %w", path, err)
	}
	var s settingsFile
	if err := json.Unmarshal(raw, &s); err != nil {
		return settingsFile{}, fmt.Errorf("hermes: parse %s: %w", path, err)
	}
	return s, nil
}

// DefaultSettingsPath is ~/.config/roost/settings.json (via os.UserConfigDir).
func DefaultSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate config dir: %w", err)
	}
	return filepath.Join(dir, filepath.FromSlash(SettingsRelPath)), nil
}

// SettingsPermWarning reports a settings file that someone else can read (it
// may carry a token). A warning, not an error: refusing to start over a chmod
// would be worse than saying so out loud.
func SettingsPermWarning(path string) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Sprintf("%s has mode %04o; want 0600 (chmod 600 %s)", path, info.Mode().Perm(), path)
	}
	return ""
}

// StartCommand is the one copyable command that brings the service up on the
// port this config points at. The token is a placeholder on purpose: printing
// the real one would put it in a terminal scrollback and in every bug report
// (docs/PRINCIPLES.md rule 8 — explain, do not leak).
func StartCommand(cfg Config) string {
	args := "hermes serve --skip-build"
	if p := cfg.Port(); p != "9119" {
		args += " --port " + p
	}
	return "HERMES_DASHBOARD_SESSION_TOKEN='<token>' " + args
}
