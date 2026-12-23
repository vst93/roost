package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The source fallback, mygo.json and roostd's default are one version. A
// release overrides them with its tag at build time, but a development build
// or a plain `go build` must not claim an older version than the last release.
func TestSourceVersionMatchesMygoJSON(t *testing.T) {
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, "mygo.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if Fallback != cfg.Version {
		t.Fatalf("internal/version/fallback.Version = %q, mygo.json version = %q; keep them in sync", Fallback, cfg.Version)
	}
}

func TestVersionParsingAndChannels(t *testing.T) {
	cases := []struct {
		in      string
		norm    string
		tag     string
		pre     bool
		channel string
	}{
		{"0.3.12", "0.3.12", "v0.3.12", false, "stable"},
		{"v0.3.12", "0.3.12", "v0.3.12", false, "stable"},
		{" 0.4.0-preview.1 ", "0.4.0-preview.1", "v0.4.0-preview.1", true, "preview"},
		{"0.4.0-beta.2", "0.4.0-beta.2", "v0.4.0-beta.2", true, "preview"},
		{"0.4.0-rc.1", "0.4.0-rc.1", "v0.4.0-rc.1", true, "preview"},
		{"0.4.0+build.7", "0.4.0+build.7", "v0.4.0+build.7", false, "stable"},
	}
	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.norm {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.norm)
		}
		if got := Tag(tc.in); got != tc.tag {
			t.Errorf("Tag(%q) = %q, want %q", tc.in, got, tc.tag)
		}
		if got := IsPrerelease(tc.in); got != tc.pre {
			t.Errorf("IsPrerelease(%q) = %v, want %v", tc.in, got, tc.pre)
		}
		if got := Channel(tc.in); got != tc.channel {
			t.Errorf("Channel(%q) = %q, want %q", tc.in, got, tc.channel)
		}
	}
}

func TestVersionCompareOrdersPreviewsBeforeRelease(t *testing.T) {
	ordered := []string{"0.3.2", "0.3.3-preview.1", "0.3.3-preview.2", "0.3.3-preview.10", "0.3.3", "0.3.12"}
	for i := 1; i < len(ordered); i++ {
		if Compare(ordered[i-1], ordered[i]) >= 0 {
			t.Errorf("Compare(%q, %q) >= 0; versions are not ordered as expected", ordered[i-1], ordered[i])
		}
	}
	if Compare("v0.3.12", "0.3.12") != 0 {
		t.Error("the leading v changed the comparison")
	}
}
