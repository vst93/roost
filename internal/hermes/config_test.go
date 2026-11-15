package hermes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// env returns a getenv func over a fixed map, so a test never sees the
// developer's real environment.
func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func writeSettings(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod settings: %v", err)
	}
	return path
}

// TestConfigPrecedence is the documented order: flags, then environment, then
// roost's own settings file, then the default port.
func TestConfigPrecedence(t *testing.T) {
	path := writeSettings(t, `{"hermes":{"url":"http://127.0.0.1:9300","token":"from-settings"}}`, 0o600)

	t.Run("default", func(t *testing.T) {
		cfg, err := LoadConfigFrom("", "", env(nil), filepath.Join(t.TempDir(), "absent.json"))
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.URL != DefaultURL || cfg.URLSource != "default" {
			t.Errorf("URL = %q (%s), want %q (default)", cfg.URL, cfg.URLSource, DefaultURL)
		}
		if cfg.Token != "" || cfg.TokenSource != "none" {
			t.Errorf("token = %q (%s), want none", cfg.Token, cfg.TokenSource)
		}
	})

	t.Run("settings", func(t *testing.T) {
		cfg, err := LoadConfigFrom("", "", env(nil), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.URL != "http://127.0.0.1:9300" || !strings.HasPrefix(cfg.URLSource, "settings ") {
			t.Errorf("URL = %q (%s), want the settings file's", cfg.URL, cfg.URLSource)
		}
		if cfg.Token != "from-settings" {
			t.Errorf("token = %q, want the settings file's", cfg.Token)
		}
	})

	t.Run("env-beats-settings", func(t *testing.T) {
		cfg, err := LoadConfigFrom("", "", env(map[string]string{
			URLEnv: "127.0.0.1:9120", TokenEnv: "from-env",
		}), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.URL != "http://127.0.0.1:9120" || cfg.URLSource != "env "+URLEnv {
			t.Errorf("URL = %q (%s), want the environment's", cfg.URL, cfg.URLSource)
		}
		if cfg.Token != "from-env" || cfg.TokenSource != "env "+TokenEnv {
			t.Errorf("token = %q (%s), want the environment's", cfg.Token, cfg.TokenSource)
		}
	})

	t.Run("flag-beats-everything", func(t *testing.T) {
		cfg, err := LoadConfigFrom("https://example.test:9443/", "from-flag", env(map[string]string{
			URLEnv: "127.0.0.1:9120", TokenEnv: "from-env",
		}), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.URL != "https://example.test:9443" {
			t.Errorf("URL = %q, want the flag's, without the trailing slash", cfg.URL)
		}
		if cfg.URLSource != "--hermes-url" || cfg.TokenSource != "--hermes-token" {
			t.Errorf("sources = %q/%q, want the flags", cfg.URLSource, cfg.TokenSource)
		}
	})
}

// TestConfigFlatSettings: a hand-written file with the flat keys is as valid as
// the nested shape.
func TestConfigFlatSettings(t *testing.T) {
	path := writeSettings(t, `{"hermes_url":"127.0.0.1:9200","hermes_token":"flat"}`, 0o600)
	cfg, err := LoadConfigFrom("", "", env(nil), path)
	if err != nil {
		t.Fatalf("LoadConfigFrom: %v", err)
	}
	if cfg.URL != "http://127.0.0.1:9200" || cfg.Token != "flat" {
		t.Errorf("cfg = %+v, want the flat keys", cfg)
	}
}

// TestConfigMalformedSettings: a typo must be an error, not a silent fall back
// to the default port (which would send the user hunting the wrong thing).
func TestConfigMalformedSettings(t *testing.T) {
	path := writeSettings(t, `{"hermes": {`, 0o600)
	if _, err := LoadConfigFrom("", "", env(nil), path); err == nil {
		t.Fatal("LoadConfigFrom accepted malformed JSON")
	} else if !strings.Contains(err.Error(), "parse") {
		t.Errorf("err = %v, want it to say the file could not be parsed", err)
	}
}

// TestSettingsPermWarning: a token file anyone can read is a warning, not a
// refusal (refusing to start over a chmod would be worse).
func TestSettingsPermWarning(t *testing.T) {
	loose := writeSettings(t, `{}`, 0o644)
	if SettingsPermWarning(loose) == "" {
		t.Error("a 0644 settings file produced no warning")
	}
	tight := writeSettings(t, `{}`, 0o600)
	if got := SettingsPermWarning(tight); got != "" {
		t.Errorf("a 0600 settings file warned: %q", got)
	}
}

// TestNormalizeURL: what a person types ("127.0.0.1:9120") and what the client
// needs ("http://127.0.0.1:9120") are not the same string.
func TestNormalizeURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"127.0.0.1:9120", "http://127.0.0.1:9120"},
		{"http://127.0.0.1:9119/", "http://127.0.0.1:9119"},
		{"https://host", "https://host"},
	}
	for _, c := range cases {
		got, err := NormalizeURL(c.in)
		if err != nil || got != c.want {
			t.Errorf("NormalizeURL(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "ftp://x", "http://", "http://x/?a=1"} {
		if _, err := NormalizeURL(bad); err == nil {
			t.Errorf("NormalizeURL(%q) accepted an invalid endpoint", bad)
		}
	}
}

// TestStartCommand: the hint is one copyable line, it names the port the user
// configured, and it never contains the real token.
func TestStartCommand(t *testing.T) {
	cfg := Config{URL: "http://127.0.0.1:9120", Token: "super-secret"}
	cmd := StartCommand(cfg)
	if !strings.Contains(cmd, "hermes serve --skip-build") {
		t.Errorf("command = %q, want `hermes serve --skip-build`", cmd)
	}
	if !strings.Contains(cmd, "--port 9120") {
		t.Errorf("command = %q, want the configured port", cmd)
	}
	if !strings.Contains(cmd, "HERMES_DASHBOARD_SESSION_TOKEN=") {
		t.Errorf("command = %q, want the token variable", cmd)
	}
	if strings.Contains(cmd, "super-secret") {
		t.Errorf("command = %q leaked the token into a terminal line", cmd)
	}
	if got := StartCommand(Config{URL: DefaultURL}); strings.Contains(got, "--port") {
		t.Errorf("command = %q, want no --port for the default 9119", got)
	}
	hint := Hint(cfg)
	if !strings.Contains(hint, "hermes serve") || !strings.Contains(hint, "/api/health") {
		t.Errorf("hint = %q, want the start command and the health check", hint)
	}
}

// TestIsLoopback: the token mode only works on this machine, so the adapter must
// be able to tell.
func TestIsLoopback(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:9119", "http://localhost:9119", "http://127.0.1.1:1"} {
		if !(Config{URL: u}).IsLoopback() {
			t.Errorf("%s was not recognized as loopback", u)
		}
	}
	for _, u := range []string{"http://192.168.1.9:9119", "https://hermes.example.test"} {
		if (Config{URL: u}).IsLoopback() {
			t.Errorf("%s was treated as loopback", u)
		}
	}
}

// TestAuthMode: the mode is a setting (env or roost's own file), never a flag —
// the CLI's flag set is compared byte-for-byte against older builds
// (docs/M41-C7.md), so a new flag would break that check for a value that is
// chosen once, not per invocation.
func TestAuthMode(t *testing.T) {
	t.Run("defaults to auto", func(t *testing.T) {
		cfg, err := LoadConfigFrom("", "", env(nil), filepath.Join(t.TempDir(), "absent.json"))
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.AuthMode != AuthAuto || cfg.AuthModeSource != "default" {
			t.Errorf("mode = %q (%s), want auto (default)", cfg.AuthMode, cfg.AuthModeSource)
		}
	})

	t.Run("settings", func(t *testing.T) {
		path := writeSettings(t, `{"hermes":{"url":"https://her.example.test","token":"t","auth":"token"}}`, 0o600)
		cfg, err := LoadConfigFrom("", "", env(nil), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.AuthMode != AuthToken || !strings.HasPrefix(cfg.AuthModeSource, "settings ") {
			t.Errorf("mode = %q (%s), want token from the settings file", cfg.AuthMode, cfg.AuthModeSource)
		}
	})

	t.Run("env beats settings", func(t *testing.T) {
		path := writeSettings(t, `{"hermes":{"auth":"password"}}`, 0o600)
		cfg, err := LoadConfigFrom("", "", env(map[string]string{AuthEnv: "token"}), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.AuthMode != AuthToken || cfg.AuthModeSource != "env "+AuthEnv {
			t.Errorf("mode = %q (%s), want the environment's", cfg.AuthMode, cfg.AuthModeSource)
		}
	})

	t.Run("provider names are understood", func(t *testing.T) {
		// A value copied out of /api/status' auth_providers must not be a typo.
		for _, tc := range []struct{ in, want string }{
			{"session-token", AuthToken},
			{"basic", AuthPassword},
			{"password-login", AuthPassword},
			{"AUTO", AuthAuto},
		} {
			got, err := NormalizeAuthMode(tc.in)
			if err != nil || got != tc.want {
				t.Errorf("NormalizeAuthMode(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		}
	})

	t.Run("an unknown mode is an error, not a guess", func(t *testing.T) {
		path := writeSettings(t, `{"hermes":{"auth":"kerberos"}}`, 0o600)
		_, err := LoadConfigFrom("", "", env(nil), path)
		if err == nil || !strings.Contains(err.Error(), "unknown auth mode") {
			t.Fatalf("err = %v, want a complaint naming the setting", err)
		}
		if !strings.Contains(err.Error(), "kerberos") {
			t.Errorf("err = %v, want the offending value quoted", err)
		}
	})
}

// TestAccountCredentialResolution (M51-H23): the account + password pair follows
// the same precedence as the token — env over the settings file — so a script and
// a desktop cannot disagree about which login is meant.
func TestAccountCredentialResolution(t *testing.T) {
	t.Run("from the settings file", func(t *testing.T) {
		path := writeSettings(t, `{"hermes":{"url":"https://her.example.test","auth":"password",`+
			`"username":"alice","password":"hunter2","refresh_token":"rt-1"}}`, 0o600)
		cfg, err := LoadConfigFrom("", "", env(nil), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.AuthMode != AuthPassword {
			t.Errorf("mode = %q, want password", cfg.AuthMode)
		}
		if cfg.Username != "alice" || cfg.Password != "hunter2" {
			t.Errorf("account = %q/%q, want alice/hunter2", cfg.Username, cfg.Password)
		}
		if cfg.RefreshToken != "rt-1" {
			t.Errorf("refresh = %q, want rt-1", cfg.RefreshToken)
		}
		if !strings.HasPrefix(cfg.AccountSource, "settings ") {
			t.Errorf("account source = %q, want the settings file", cfg.AccountSource)
		}
	})

	t.Run("the environment wins", func(t *testing.T) {
		path := writeSettings(t, `{"hermes":{"username":"alice","password":"from-file"}}`, 0o600)
		cfg, err := LoadConfigFrom("", "", env(map[string]string{
			UsernameEnv: "bob",
			PasswordEnv: "from-env",
			RefreshEnv:  "rt-env",
		}), path)
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.Username != "bob" || cfg.Password != "from-env" || cfg.RefreshToken != "rt-env" {
			t.Errorf("account = %q/%q/%q, want the environment's", cfg.Username, cfg.Password, cfg.RefreshToken)
		}
		if cfg.AccountSource != "env "+UsernameEnv {
			t.Errorf("account source = %q, want the environment", cfg.AccountSource)
		}
	})

	t.Run("no credential says so", func(t *testing.T) {
		cfg, err := LoadConfigFrom("", "", env(nil), filepath.Join(t.TempDir(), "absent.json"))
		if err != nil {
			t.Fatalf("LoadConfigFrom: %v", err)
		}
		if cfg.Username != "" || cfg.Password != "" || cfg.AccountSource != "none" {
			t.Errorf("account = %q/%q (%s), want none", cfg.Username, cfg.Password, cfg.AccountSource)
		}
		if cfg.HasPasswordCreds() {
			t.Error("HasPasswordCreds reported a credential that is not there")
		}
	})

	t.Run("a password alone is not a credential", func(t *testing.T) {
		cfg := Config{Username: "alice"}
		if cfg.HasPasswordCreds() {
			t.Error("HasPasswordCreds accepted a username with no password")
		}
	})
}
