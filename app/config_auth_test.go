//go:build !js

package main

import "testing"

// Starting the desktop must keep the same credential as Save and the CLI.
// No connection is opened: this checks the actual startup wiring, including
// the source that will make the first request, without attempting a login.
func TestDesktopStartupKeepsHermesAuthentication(t *testing.T) {
	for _, fromEnv := range []bool{false, true} {
		name := "saved account"
		if fromEnv {
			name = "environment overrides saved account"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			for _, key := range []string{"ROOST_HUB", "ROOST_TOKEN", "ROOST_HERMES_URL", "ROOST_HERMES_TOKEN", "ROOST_HERMES_AUTH", "ROOST_HERMES_USERNAME", "ROOST_HERMES_PASSWORD", "ROOST_HERMES_REFRESH_TOKEN"} {
				t.Setenv(key, "")
			}
			want := endpoint{
				URL: "https://hermes.example", Token: "saved-token",
				Auth: authModePassword, Username: "saved-user", Password: " saved-password ",
			}
			if err := saveSettings(defaultSettingsPath(), appSettings{Hermes: want}); err != nil {
				t.Fatal(err)
			}
			if fromEnv {
				want.Auth, want.Username, want.Password = authModeToken, "env-user", " env-password "
				t.Setenv("ROOST_HERMES_AUTH", want.Auth)
				t.Setenv("ROOST_HERMES_USERNAME", want.Username)
				t.Setenv("ROOST_HERMES_PASSWORD", want.Password)
			}
			cfg := defaultConfig()
			if cfg.settings.Hermes != want {
				t.Error("startup settings lost the resolved authentication fields")
			}
			source, ok := cfg.src.(*hermesSource)
			if !ok || source.cfg == nil {
				t.Fatal("startup did not create a direct Hermes source")
			}
			h := source.cfg
			if h.AuthMode != want.Auth || h.Username != want.Username || h.Password != want.Password || h.Token != want.Token {
				t.Error("first connection would use different credentials than the settings")
			}
			if authModeIndex(cfg.settings.Hermes.Auth) != authModeIndex(want.Auth) {
				t.Error("startup selected the wrong authentication segment")
			}
		})
	}
}
