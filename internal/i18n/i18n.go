// Package i18n is roost's copy table (UI contract §2.5).
//
// Every word a person reads comes from here: the views take a key, not a
// literal, and the two catalogs below hold the two languages. The point is not
// translation for its own sake — it is that "what does this screen say?" is one
// file to read, and "is anything still hardcoded?" is one test to run
// (app/i18n_test.go parses the view layer's AST and fails on a literal).
//
// # Shape
//
//	keys.go   the key set, as typed constants (KeySend, KeyHubURLLabel, …)
//	en.go     the English words, one line per key
//	zh.go     the Chinese words, one line per key
//
// A key is a symbol rather than an English sentence so that the same English
// word can be two keys with two different translations ("Done" the button vs
// "Done" the session group), and so that rewording one screen cannot silently
// reword another.
//
// # Fallback
//
// A key missing from the Chinese table reads as English at run time rather than
// as a blank label or as "hubURLLabel" on a real screen. That is the right
// behaviour for a person and the wrong one for a build, so TestCatalogsAgree
// fails if the two tables ever disagree in either direction, and
// TestCatalogVerbsAgree fails if a `%d`/`%s` is dropped in translation (a
// dropped verb prints "%!d(MISSING)" on a real screen).
//
// # Current locale
//
// The locale is a window-level fact, like the theme: it comes from the settings
// file (`ui.language`, written by the settings panel's picker) or, on a first
// run, from the environment ($LC_ALL, $LC_MESSAGES, $LANG — POSIX order). The
// window applies it before building its tree and rebuilds when it changes, so
// Current is a package variable for the same reason app/theme.go's palette is:
// the whole tree reads it while it builds.
package i18n

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Locale is one of the catalogs roost ships.
type Locale string

const (
	// ZH is 简体中文.
	ZH Locale = "zh"
	// EN is English, and the fallback: every key exists here.
	EN Locale = "en"
)

// locales is the picker's order: the two catalogs, the fallback first.
var locales = []Locale{EN, ZH}

// Locales returns the locales roost ships, in picker order.
func Locales() []Locale { return append([]Locale(nil), locales...) }

// localeFor normalizes a tag: "zh", "zh-CN", "zh_CN.UTF-8" are all ZH; anything
// else is EN. It is the same rule for a settings value and for $LANG, because
// both are a person's spelling of a language and neither is validated input.
func localeFor(tag string) Locale {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if tag == "" {
		return EN
	}
	// "zh_CN.UTF-8" → "zh"; "zh-hans-cn" → "zh". The language subtag is the part
	// before the first separator, and that is all roost distinguishes.
	if i := strings.IndexAny(tag, "_-.@"); i >= 0 {
		tag = tag[:i]
	}
	if tag == "zh" {
		return ZH
	}
	return EN
}

// FromEnv is the locale the environment asks for, in POSIX precedence: LC_ALL
// beats LC_MESSAGES beats LANG. An unset or "C"/"POSIX" value is EN.
func FromEnv() Locale {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return localeFor(v)
		}
	}
	return EN
}

// Resolve is the locale a window opens with: the saved preference when it names
// one of roost's catalogs, else the environment's. A settings file is not
// validated input, so an unknown word falls through to the environment instead
// of to a third catalog that does not exist.
func Resolve(saved string) Locale {
	if l, ok := Parse(saved); ok {
		return l
	}
	return FromEnv()
}

// Parse reads a settings value: "zh"/"en" (any case, any region) is that
// catalog; anything else is "no preference" (false).
func Parse(raw string) (Locale, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	// The language subtag, before any region or encoding: "zh-CN" → "zh".
	tag := strings.ToLower(raw)
	if i := strings.IndexAny(tag, "_-.@"); i >= 0 {
		tag = tag[:i]
	}
	switch tag {
	case string(ZH):
		return ZH, true
	case string(EN):
		return EN, true
	}
	// A language roost does not ship is "no preference", not "English": the
	// environment still gets to answer, and it may well say zh.
	return "", false
}

// current is the locale of the window being built.
var current = EN

// Current is the locale the window is being built in.
func Current() Locale { return current }

// SetCurrent switches the window's language. The caller rebuilds its tree: the
// words were read while it built, so a switch is a re-render, not a repaint.
func SetCurrent(l Locale) {
	if _, ok := catalog(l); !ok {
		l = EN
	}
	current = l
}

// T is the lookup in a named locale: the English fallback first, then the key
// itself. Returning the key rather than "" is deliberate — a typo at a call site
// is then visible on screen instead of silently blank.
func T(l Locale, key Key) string {
	cat, ok := catalog(l)
	if !ok {
		cat = catalogEN
	}
	if v, ok := cat[key]; ok && v != "" {
		return v
	}
	if v, ok := catalogEN[key]; ok && v != "" {
		return v
	}
	return string(key)
}

// S is T in the current locale.
func S(key Key) string { return T(current, key) }

// Tf is T for a key with format verbs: "%d sessions". Every catalog's version of
// a key carries the same verbs, and TestCatalogVerbsAgree checks that.
func Tf(l Locale, key Key, args ...any) string { return fmt.Sprintf(T(l, key), args...) }

// Sf is Tf in the current locale.
func Sf(key Key, args ...any) string { return Tf(current, key, args...) }

// Keys returns every key in the English catalog, sorted. The authoritative key
// set is keys.go's AllKeys, and TestCatalogsAgree checks that the three agree.
func Keys() []string {
	out := make([]string, 0, len(catalogEN))
	for k := range catalogEN {
		out = append(out, string(k))
	}
	sort.Strings(out)
	return out
}

// catalog is the table for a locale, and false for one roost does not ship.
func catalog(l Locale) (map[Key]string, bool) {
	switch l {
	case EN:
		return catalogEN, true
	case ZH:
		return catalogZH, true
	}
	return nil, false
}
