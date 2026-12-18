package app

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

func TestSSHConfigReadsOnlyTheCredentialForTheChosenAuth(t *testing.T) {
	a := &App{secretCache: map[string]string{
		"s1/sshpass":    "pw",
		"s1/sshkeypass": "kp",
		"s1/token":      "tok",
	}}
	for _, tc := range []struct {
		auth       string
		password   string
		passphrase string
	}{
		{"", "", ""},
		{"agent", "", ""},
		{"password", "pw", ""},
		{"key", "", "kp"},
	} {
		cfg := a.sshConfig(sourceForTest("s1", tc.auth), "", "herdr")
		if cfg.Password != tc.password || cfg.KeyPassphrase != tc.passphrase {
			t.Errorf("auth %q: password=%q passphrase=%q, want %q/%q", tc.auth, cfg.Password, cfg.KeyPassphrase, tc.password, tc.passphrase)
		}
	}
}

func sourceForTest(id, auth string) core.Source {
	return core.Source{ID: core.SourceID(id), SSHAuth: auth}
}

func TestSecretCacheRemembersWrittenValuesAndForgetsRemovedOnes(t *testing.T) {
	a := &App{}
	a.rememberSecret("s1", "token", "tok")
	if got := a.secret("s1", "token"); got != "tok" {
		t.Fatalf("cached secret = %q, want tok", got)
	}
	a.forgetSecrets("s1")
	a.secretMu.Lock()
	_, kept := a.secretCache["s1/token"]
	a.secretMu.Unlock()
	if kept {
		t.Error("forgetSecrets kept the removed credential")
	}
}
