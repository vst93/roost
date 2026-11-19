package main

// The test suite's language (M169-U5).
//
// The window's language follows the environment on a first run ($LC_ALL,
// $LC_MESSAGES, $LANG — i18n.FromEnv). That is the right behaviour for a person
// and a trap for a test: this machine's LANG is zh_CN.UTF-8, so every test that
// finds a control by its word ("Send", "Settings", "Black") would look for an
// English label in a Chinese window.
//
// So the suite pins the environment to English once, before any test builds a
// window. The tests that are *about* the language switch set their own value
// through the settings file or the picker, which is the path a person takes —
// nothing here weakens what those tests check.
//
// This is not a workaround for a bug: a window that speaks the operator's
// language is the feature. The alternative — tests asserting whichever language
// the CI machine happens to have — would make the suite pass or fail by locale,
// which is worse than either choice.

import (
	"os"
	"testing"
)

// TestMain pins the environment for every test in this package.
func TestMain(m *testing.M) {
	// Explicitly English, and unset the overrides so a developer's shell cannot
	// change what the suite asserts.
	_ = os.Unsetenv("LC_ALL")
	_ = os.Unsetenv("LC_MESSAGES")
	_ = os.Setenv("LANG", "en_US.UTF-8")
	os.Exit(m.Run())
}
