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
	// The account + password flow's two secrets (M51-H23). Env is how a script
	// logs in without writing a password to a file; settings.json (0600) is how
	// a desktop remembers it.
	UsernameEnv = "ROOST_HERMES_USERNAME"
	PasswordEnv = "ROOST_HERMES_PASSWORD"
	// RefreshEnv is a refresh token from an earlier login: with one, a restart
	// renews instead of asking the service for a password again.
	RefreshEnv = "ROOST_HERMES_REFRESH"
	// AuthEnv selects the credential mechanism (M50-H22). It exists because the
	// CLI has no --hermes-auth flag on purpose: the flag set is compared
	// byte-for-byte against older builds (docs/M41-C7.md), and a mode is a
	// setting, not a per-invocation choice.
	AuthEnv = "ROOST_HERMES_AUTH"
)

// The credential mechanisms roost knows. A Hermes instance publishes which ones
// it accepts on the public `GET /api/status` (`auth_providers`); the two that
// matter here are `session-token` (a fixed token the deployment was started
// with) and `basic` (an account + password login).
const (
	// AuthAuto lets the service decide: the token is tried first, and when the
	// instance only offers an interactive login the failure explains that
	// instead of complaining about a loopback address.
	AuthAuto = "auto"
	// AuthToken is the deployment session token. It is the only mode a
	// non-loopback endpoint can use without a human typing a password.
	AuthToken = "token"
	// AuthPassword is the account + password (PKCE) flow (M51-H23): the four
	// native routes in docs/HERMES-API.md §3.2 turn `dashboard.basic_auth`
	// credentials into a Bearer access token, which is then used exactly like a
	// deployment session token.
	AuthPassword = "password"
)

// NormalizeAuthMode maps what a person (or a settings file) wrote onto one of
// the three modes. The aliases are the provider names the service itself uses,
// so a value copied out of `/api/status` is understood.
func NormalizeAuthMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", AuthAuto:
		return AuthAuto, nil
	case AuthToken, "session-token", "session_token":
		return AuthToken, nil
	case AuthPassword, "basic", "account", "password-login":
		return AuthPassword, nil
	}
	return "", fmt.Errorf("unknown auth mode %q (want %s, %s or %s)", raw, AuthToken, AuthPassword, AuthAuto)
}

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

	// AuthMode is one of AuthAuto/AuthToken/AuthPassword ("" means auto). It
	// only changes *how* a credential is sent and what a refusal says: the
	// transport is the same REST + JSON-RPC surface either way.
	AuthMode string

	// The account + password credential (AuthMode=password). Username/Password
	// are only ever sent to /auth/password-login; RefreshToken is what a restart
	// can reuse instead of the password.
	Username     string
	Password     string
	RefreshToken string

	// Session is the live login for AuthMode=password: one access token, shared
	// by the REST client and the WebSocket so one endpoint logs in once. nil in
	// token mode, and filled by Open (or a caller that wants its own lifetime).
	Session *Session

	URLSource      string // "--hermes-url", "env ROOST_HERMES_URL", "settings <path>", "default"
	TokenSource    string // "--hermes-token", "env ROOST_HERMES_TOKEN", "settings <path>", "none"
	AuthModeSource string // "env ROOST_HERMES_AUTH", "settings <path>", "default"
	AccountSource  string // "env ROOST_HERMES_USERNAME", "settings <path>", "none"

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

	// The account + password credential, resolved the same way as the token.
	switch {
	case strings.TrimSpace(getenv(UsernameEnv)) != "":
		cfg.Username, cfg.AccountSource = strings.TrimSpace(getenv(UsernameEnv)), "env "+UsernameEnv
	case settings.Username() != "":
		cfg.Username, cfg.AccountSource = settings.Username(), "settings "+settingsPath
	default:
		cfg.AccountSource = "none"
	}
	switch {
	case getenv(PasswordEnv) != "":
		cfg.Password = getenv(PasswordEnv)
	case settings.Password() != "":
		cfg.Password = settings.Password()
	}
	switch {
	case strings.TrimSpace(getenv(RefreshEnv)) != "":
		cfg.RefreshToken = strings.TrimSpace(getenv(RefreshEnv))
	case settings.RefreshToken() != "":
		cfg.RefreshToken = settings.RefreshToken()
	}

	// The auth mode is a setting, never a flag (see AuthEnv).
	rawMode := ""
	switch {
	case strings.TrimSpace(getenv(AuthEnv)) != "":
		rawMode, cfg.AuthModeSource = getenv(AuthEnv), "env "+AuthEnv
	case settings.Auth() != "":
		rawMode, cfg.AuthModeSource = settings.Auth(), "settings "+settingsPath
	default:
		cfg.AuthModeSource = "default"
	}
	mode, err := NormalizeAuthMode(rawMode)
	if err != nil {
		return Config{}, fmt.Errorf("hermes: %s: %w", cfg.AuthModeSource, err)
	}
	cfg.AuthMode = mode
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

// EffectiveMode reports the credential mechanism that will actually be used.
//
// `auto` means "use what is configured": a session token when there is one,
// otherwise a complete account + password pair (or a refresh token left by an
// earlier login). With neither it stays on token mode, so the 401 explanation
// can name both ways in (internal/hermes/authmode.go).
func (c Config) EffectiveMode() string {
	switch c.AuthMode {
	case AuthPassword:
		return AuthPassword
	case AuthToken:
		return AuthToken
	}
	if strings.TrimSpace(c.Token) != "" {
		return AuthToken
	}
	if c.HasPasswordCreds() || strings.TrimSpace(c.RefreshToken) != "" {
		return AuthPassword
	}
	return AuthToken
}

// Prepare fills in the live login when the effective mode is the account +
// password one, and clears the token: one endpoint has one credential
// mechanism, never two at once. The returned Config owns one Session, which the
// REST client and the WebSocket then share — a caller that calls Prepare twice
// gets two logins.
//
// Callers are the places that build a Config once per connection (the adapter's
// Open, the settings panel's probe, `roostd connect`). NewREST and Dial
// deliberately do *not* call it: they use whatever Session the caller handed
// them.
func (c Config) Prepare() Config {
	if c.EffectiveMode() != AuthPassword || c.Session != nil {
		return c
	}
	if !c.HasPasswordCreds() && strings.TrimSpace(c.RefreshToken) == "" {
		return c // nothing to log in with; Open says so in one sentence
	}
	c.Session = NewSession(c)
	c.Token = ""
	return c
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

// IsLoopback reports whether the endpoint is on this machine. It decides *how*
// the token travels (docs/HERMES-API.md §3): a loopback instance accepts the
// legacy `X-Hermes-Session-Token` header, a remote one is behind the dashboard
// gate and wants `Authorization: Bearer` plus a one-shot WebSocket ticket.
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
		URL          string `json:"url"`
		Token        string `json:"token"`
		Auth         string `json:"auth"`
		Username     string `json:"username"`
		Password     string `json:"password"`
		RefreshToken string `json:"refresh_token"`
	} `json:"hermes"`
	HermesURL      string `json:"hermes_url"`
	HermesToken    string `json:"hermes_token"`
	HermesAuth     string `json:"hermes_auth"`
	HermesUsername string `json:"hermes_username"`
	HermesPassword string `json:"hermes_password"`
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

func (s settingsFile) Auth() string {
	if v := strings.TrimSpace(s.Hermes.Auth); v != "" {
		return v
	}
	return strings.TrimSpace(s.HermesAuth)
}

func (s settingsFile) Username() string {
	if v := strings.TrimSpace(s.Hermes.Username); v != "" {
		return v
	}
	return strings.TrimSpace(s.HermesUsername)
}

func (s settingsFile) Password() string {
	if s.Hermes.Password != "" {
		return s.Hermes.Password
	}
	return s.HermesPassword
}

func (s settingsFile) RefreshToken() string {
	return strings.TrimSpace(s.Hermes.RefreshToken)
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

// DefaultSettingsPath is settings.json in the user's config directory, as
// os.UserConfigDir() names it: ~/.config/roost/settings.json on Linux,
// %AppData%\roost\settings.json on Windows,
// $HOME/Library/Application Support/roost/settings.json on macOS. The desktop
// (app/store/desktop/store.c) writes the same three paths — the file has one
// reader and one writer, so a Save in the window is visible to roostd
// (docs/M227-D1.md).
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
