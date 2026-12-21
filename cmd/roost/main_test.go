package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The entry point is the one Go package here with no test, and most of it is
// mygo's window plumbing that cannot run without a display. One piece is pure
// policy that a person can get wrong on every platform: which system language
// turns the interface Chinese. It slices the value, so a one-letter setting is
// the difference between English and a panic at startup.

func env(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func TestLanguageIsChinese(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]string
		want   bool
	}{
		{"nothing set", nil, false},
		{"empty", map[string]string{"LANG": ""}, false},
		{"english", map[string]string{"LANG": "en_US.UTF-8"}, false},
		// A one-letter value would panic on v[:2]; it must simply not match.
		{"one letter", map[string]string{"LANG": "z"}, false},
		{"zh", map[string]string{"LANG": "zh"}, true},
		{"zh_CN", map[string]string{"LANG": "zh_CN.UTF-8"}, true},
		{"zh-Hans", map[string]string{"LANG": "zh-Hans"}, true},
		{"zh-Hant", map[string]string{"LANG": "zh-Hant"}, true},
		// LC_ALL overrides LANG for message catalogs, so it is consulted too.
		{"only LC_ALL", map[string]string{"LC_ALL": "zh_TW.Big5"}, true},
		{"only LC_MESSAGES", map[string]string{"LC_MESSAGES": "zh_CN"}, true},
		{"only LANGUAGE", map[string]string{"LANGUAGE": "zh_CN:en"}, true},
		// Priority: LANG wins over a later variable, which is what the loop order
		// means; the first zh wins, so a zh LANG is not overridden by an en LC_ALL.
		{"LANG zh, LC_ALL en", map[string]string{"LANG": "zh_CN", "LC_ALL": "en_US"}, true},
		{"LANG en, LC_ALL zh", map[string]string{"LANG": "en_US", "LC_ALL": "zh_CN"}, true},
		// A prefix that is not zh must not match, including one that starts the
		// same way.
		{"zhx", map[string]string{"LANG": "zhx"}, true},
		{"zhu", map[string]string{"LANG": "zhu"}, true},
		{"ZHS uppercase", map[string]string{"LANG": "ZH_CN"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := languageIsChinese(env(tc.values))
			if got != tc.want {
				t.Errorf("languageIsChinese(%v) = %v, want %v", tc.values, got, tc.want)
			}
		})
	}
}

// The short values must not panic: the function slices v[:2], and a panic at
// startup is the one failure a person cannot work around.
func TestShortEnvironmentValuesDoNotPanic(t *testing.T) {
	for _, v := range []string{"", "z", "Z", "1"} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("languageIsChinese panicked on %q: %v", v, r)
				}
			}()
			languageIsChinese(env(map[string]string{"LANG": v}))
		}()
	}
}

// A release build links mygo.json's version as mygo's package version; the
// app reports that rather than a stale source constant, so the binary, the
// installer and the tag agree.
func TestAppVersionPrefersThePackagedVersion(t *testing.T) {
	defer func(v string) { mygo.App.SetVersion(v) }(mygo.App.Version())
	mygo.App.SetVersion("1.4.2")
	if got := appVersion(); got != "1.4.2" {
		t.Fatalf("appVersion() = %q, want the packaged version", got)
	}
	mygo.App.SetVersion("")
	if got := appVersion(); got != version {
		t.Fatalf("appVersion() without a packaged version = %q, want the source default %q", got, version)
	}
}

// The desktop window remembers where and how large it was closed, and whether
// it was maximized or full screen. MyGo keys that state by StateKey; without
// one the frame would reset to 1240×820 every launch.
func TestMainWindowRemembersItsFrame(t *testing.T) {
	opts := mainWindowOptions(ui.View(func() {}))
	if opts.StateKey == "" || opts.StateKey != mainWindowStateKey {
		t.Fatalf("window StateKey = %q, want %q", opts.StateKey, mainWindowStateKey)
	}
	if opts.Width <= 0 || opts.Height <= 0 || opts.MinWidth <= 0 || opts.MinHeight <= 0 {
		t.Errorf("window frame = %dx%d (min %dx%d), want positive defaults", opts.Width, opts.Height, opts.MinWidth, opts.MinHeight)
	}
}
