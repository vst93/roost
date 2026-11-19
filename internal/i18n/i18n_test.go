package i18n

// The catalogs' own tests: the three files agree, the verbs survive
// translation, and a locale tag is read the way a person writes one.

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// TestCatalogsAgree is the contract §2.5 rule as a test: keys.go, en.go and zh.go
// are the same set. A key with no English line is a blank label; a key with no
// Chinese line is a half-translated screen; a line with no key is a translation
// nobody can reach.
func TestCatalogsAgree(t *testing.T) {
	declared := make(map[Key]bool, len(AllKeys()))
	for _, k := range AllKeys() {
		if declared[k] {
			t.Errorf("keys.go declares %q twice", k)
		}
		declared[k] = true
	}

	for key := range declared {
		if _, ok := catalogEN[key]; !ok {
			t.Errorf("keys.go declares %q but en.go has no line", key)
		}
		if _, ok := catalogZH[key]; !ok {
			t.Errorf("keys.go declares %q but zh.go has no line", key)
		}
	}
	for key := range catalogEN {
		if !declared[key] {
			t.Errorf("en.go has %q but keys.go does not declare it", key)
		}
	}
	for key := range catalogZH {
		if !declared[key] {
			t.Errorf("zh.go has %q but keys.go does not declare it", key)
		}
	}

	// The English catalog is the fallback, so an empty line there is a key that
	// shows as "" — the one case a fallback cannot save.
	for key, v := range catalogEN {
		if strings.TrimSpace(v) == "" {
			t.Errorf("en.go's %q is empty", key)
		}
	}
	for key, v := range catalogZH {
		if strings.TrimSpace(v) == "" {
			t.Errorf("zh.go's %q is empty (drop the line to fall back to English)", key)
		}
	}
}

// verb is one format directive: "%d", "%s", "%v", "%.2f". The width and flags
// are part of it because "%.1f" and "%f" are different formats.
var verb = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)

// TestCatalogVerbsAgree is the test that stops a translation from breaking a
// formatted line: every verb in the English sentence must appear in the Chinese
// one, with the same count, or a real screen prints "%!d(MISSING)".
func TestCatalogVerbsAgree(t *testing.T) {
	for key, en := range catalogEN {
		zh, ok := catalogZH[key]
		if !ok {
			continue // TestCatalogsAgree already failed this
		}
		want := verb.FindAllString(en, -1)
		got := verb.FindAllString(zh, -1)
		if len(want) != len(got) {
			t.Errorf("%q: en has %v, zh has %v", key, want, got)
			continue
		}
		// Order matters too: "%s · %d" translated as "%d · %s" would swap the
		// arguments. Comparing the sorted multisets catches a dropped verb;
		// comparing position by position catches a swap.
		for i := range want {
			if want[i] != got[i] {
				t.Errorf("%q: verb %d is %q in en, %q in zh", key, i, want[i], got[i])
			}
		}
	}
}

// TestT falls back the way the doc comment promises: an unknown locale is
// English, an unknown key is itself (visible, not blank), and a key the Chinese
// table has is Chinese.
func TestT(t *testing.T) {
	if got := T(EN, KeySend); got != "Send" {
		t.Errorf("T(EN, send) = %q", got)
	}
	if got := T(ZH, KeySend); got != "发送" {
		t.Errorf("T(ZH, send) = %q", got)
	}
	if got := T(Locale("fr"), KeySend); got != "Send" {
		t.Errorf("T(fr, send) = %q, want the English fallback", got)
	}
	if got := T(EN, Key("no.such.key")); got != "no.such.key" {
		t.Errorf("T(EN, unknown) = %q, want the key itself", got)
	}
}

// TestSFollowsCurrent is the window-level switch: S reads Current, and
// SetCurrent refuses a locale roost does not ship (a third catalog would render
// as a table of English, which is worse than saying en).
func TestSFollowsCurrent(t *testing.T) {
	defer SetCurrent(EN)
	SetCurrent(ZH)
	if got := S(KeySettings); got != "设置" {
		t.Errorf("S(settings) in ZH = %q", got)
	}
	SetCurrent(Locale("fr"))
	if got := S(KeySettings); got != "Settings" {
		t.Errorf("S(settings) after SetCurrent(fr) = %q, want the English fallback", got)
	}
}

// TestTf is the formatted lookup: the verbs are filled, and the locale decides
// which sentence carries them.
func TestTf(t *testing.T) {
	if got := Tf(EN, KeySessionMany, 3); got != "3 sessions" {
		t.Errorf("Tf(EN, sessionMany, 3) = %q", got)
	}
	if got := Tf(ZH, KeySessionMany, 3); got != "3 个会话" {
		t.Errorf("Tf(ZH, sessionMany, 3) = %q", got)
	}
}

// TestLocaleFor is the tag normalization: the spellings a person's environment
// actually carries, and the one case that must not be guessed at (a language
// roost does not ship is English, not "close enough").
func TestLocaleFor(t *testing.T) {
	cases := map[string]Locale{
		"":              EN,
		"C":             EN,
		"POSIX":         EN,
		"en":            EN,
		"en_US.UTF-8":   EN,
		"zh":            ZH,
		"zh-CN":         ZH,
		"zh_CN.UTF-8":   ZH,
		"zh-Hans-CN":    ZH,
		"ZH_TW.Big5":    ZH,
		"ja_JP.UTF-8":   EN, // a language roost does not ship
		"  zh_CN.UTF-8": ZH, // a trailing space in a settings file
	}
	for tag, want := range cases {
		if got := localeFor(tag); got != want {
			t.Errorf("localeFor(%q) = %q, want %q", tag, got, want)
		}
	}
}

// TestFromEnvPrecedence is POSIX's order: LC_ALL beats LC_MESSAGES beats LANG.
// The variables are set for the duration of one test, so no other test in this
// package may depend on the ambient locale.
func TestFromEnvPrecedence(t *testing.T) {
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LC_ALL", "")
	if got := FromEnv(); got != EN {
		t.Errorf("FromEnv with LANG=en = %q", got)
	}
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LC_MESSAGES", "zh_CN.UTF-8")
	if got := FromEnv(); got != ZH {
		t.Errorf("FromEnv with LC_MESSAGES=zh = %q, want LC_MESSAGES to win over LANG", got)
	}
	t.Setenv("LC_ALL", "en_US.UTF-8")
	if got := FromEnv(); got != EN {
		t.Errorf("FromEnv with LC_ALL=en = %q, want LC_ALL to win over LC_MESSAGES", got)
	}
}

// TestResolve is the settings value's rule: a saved preference wins, an unknown
// one falls through to the environment rather than to a third catalog.
func TestResolve(t *testing.T) {
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	if got := Resolve("zh"); got != ZH {
		t.Errorf("Resolve(zh) = %q", got)
	}
	if got := Resolve("zh-CN"); got != ZH {
		t.Errorf("Resolve(zh-CN) = %q", got)
	}
	if got := Resolve(""); got != EN {
		t.Errorf("Resolve(empty) = %q, want the environment's", got)
	}
	if got := Resolve("klingon"); got != EN {
		t.Errorf("Resolve(klingon) = %q, want the environment's", got)
	}
}

// TestParse is the settings-value half of the same rule, with the "no
// preference" case made explicit.
func TestParse(t *testing.T) {
	if l, ok := Parse("ZH_cn"); !ok || l != ZH {
		t.Errorf("Parse(ZH_cn) = %q, %v", l, ok)
	}
	if l, ok := Parse("en"); !ok || l != EN {
		t.Errorf("Parse(en) = %q, %v", l, ok)
	}
	if l, ok := Parse(""); ok || l != "" {
		t.Errorf("Parse(empty) = %q, %v, want no preference", l, ok)
	}
	if l, ok := Parse("klingon"); ok || l != "" {
		t.Errorf("Parse(klingon) = %q, %v, want no preference", l, ok)
	}
}

// TestKeysSorted is the small guarantee the tests and the settings picker rely
// on: Keys is stable, sorted and complete.
func TestKeysSorted(t *testing.T) {
	keys := Keys()
	if len(keys) != len(AllKeys()) {
		t.Fatalf("%d keys, %d declared", len(keys), len(AllKeys()))
	}
	for i := 1; i < len(keys); i++ {
		if keys[i] < keys[i-1] {
			t.Fatalf("Keys() is not sorted at %d: %q then %q", i, keys[i-1], keys[i])
		}
	}
}

// TestZhIsChinese is a coarse but real check that the Chinese table was not
// filled with English: the sentences a person reads most carry CJK characters.
// It is not a translation review — it catches the case where a line was copied
// from en.go and nobody noticed.
func TestZhIsChinese(t *testing.T) {
	mustBeChinese := []Key{
		KeySend, KeyCancel, KeySettings, KeySave, KeyDone, KeyTestConnection,
		KeyRefresh, KeyHubNeededText, KeyPickText, KeyApprovalsTitle,
		KeyGroupConnection, KeyGroupAppearance, KeyGroupAbout,
		KeyHermesURLLabel, KeyHubURLLabel, KeyAppearanceNote, KeyAboutIntro,
		KeyHelpHermesURL, KeyHelpHubURL, KeySearchPlaceholder, KeySendOff,
	}
	cjk := regexp.MustCompile(`[\p{Han}]`)
	for _, key := range mustBeChinese {
		if !cjk.MatchString(catalogZH[key]) {
			t.Errorf("%q's Chinese line has no Chinese in it: %q", key, catalogZH[key])
		}
	}
	// The reverse: the English table must not contain Chinese. A line pasted the
	// wrong way round is as wrong as an untranslated one.
	for key, v := range catalogEN {
		if cjk.MatchString(v) {
			t.Errorf("en.go's %q contains Chinese: %q", key, v)
		}
	}
}

// TestTfDoesNotPanic is the shape a caller gets wrong: a key with verbs called
// with too few arguments prints %!d(MISSING) rather than panicking, which is the
// behaviour a form should have (a broken sentence, not a dead window).
func TestTfDoesNotPanic(t *testing.T) {
	got := Tf(EN, KeySessionMany)
	if !strings.Contains(got, "MISSING") {
		t.Errorf("Tf(sessionMany) with no args = %q, want the fmt marker", got)
	}
	_ = fmt.Sprint(got) // keep fmt imported for the readers of this file
}
