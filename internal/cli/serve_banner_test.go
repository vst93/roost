package cli

import (
	"strings"
	"testing"

	hermesapi "github.com/vst93/roost/internal/hermes"
)

// The banner is the operator's only statement of which credential the hub will
// send. M59-B8 found it wrong in the one case the browser run needs: a hub
// logging in with an account warned "no Hermes token configured", which points
// at a credential the endpoint does not use.
func TestHermesBannerNamesTheMechanismThatWillBeUsed(t *testing.T) {
	cases := []struct {
		name    string
		cfg     hermesapi.Config
		want    []string // substrings the line must carry
		avoid   []string // substrings it must not
		warning bool
	}{
		{
			name: "token mode",
			cfg: hermesapi.Config{
				URL: "http://127.0.0.1:9119", URLSource: "--hermes-url",
				Token: "secret", TokenSource: "--hermes-token",
			},
			want:  []string{"auth token", "http://127.0.0.1:9119 (--hermes-url"},
			avoid: []string{"account", "auth password"},
		},
		{
			name: "account mode",
			cfg: hermesapi.Config{
				URL: "http://127.0.0.1:9161", URLSource: "env ROOST_HERMES_URL",
				Username: "probe", Password: "pw",
				AccountSource: "env ROOST_HERMES_USERNAME", TokenSource: "none",
			},
			want:  []string{"auth password", "account from env ROOST_HERMES_USERNAME"},
			avoid: []string{"auth token"},
		},
		{
			name: "account mode with a stale token configured",
			cfg: hermesapi.Config{
				URL: "http://127.0.0.1:9161", URLSource: "settings /tmp/settings.json",
				Username: "probe", Password: "pw", AuthMode: hermesapi.AuthPassword,
				AccountSource: "settings /tmp/settings.json", Token: "stale", TokenSource: "settings /tmp/settings.json",
			},
			// Prepare() would drop it; the line has to say so rather than imply
			// both credentials go out.
			want: []string{"auth password", "the session token is not sent"},
		},
		{
			name: "nothing configured",
			cfg: hermesapi.Config{
				URL: "http://127.0.0.1:9119", URLSource: "default",
				TokenSource: "none", AccountSource: "none",
			},
			want:    []string{"auth token"},
			warning: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line, warning := hermesBanner(tc.cfg)
			for _, w := range tc.want {
				if !strings.Contains(line, w) {
					t.Fatalf("line %q does not name %q", line, w)
				}
			}
			for _, a := range tc.avoid {
				if strings.Contains(line, a) {
					t.Fatalf("line %q mentions %q", line, a)
				}
			}
			if tc.warning != (warning != "") {
				t.Fatalf("warning = %q, want a warning: %t", warning, tc.warning)
			}
			// The password itself must never reach a log line.
			if strings.Contains(line, tc.cfg.Password) && tc.cfg.Password != "" {
				t.Fatalf("line %q leaked the password", line)
			}
		})
	}
}
