package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestDeepLinksSurviveEscapedSeparators(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	for _, k := range // R48: a deep link is the one interface with no UI to correct a mistake.
	//
	// SessionURL escapes the source and the id, but HandleURL split the *decoded*
	// path, so "a%2Fb" became two segments: the link a notification carried for
	// source "a/b", session "x/y" opened source "a" with session "b/x/y" — a
	// different conversation, silently, with no error. It is the same shape as the
	// rest of this project's defects: the code and the thing it claims to do
	// disagree, and nothing fails.
	// TestDeepLinksSurviveEscapedSeparators is G0: the round trip holds for ids that
	// contain the characters a runtime is free to use — a slash, a colon, spaces, a
	// percent, a hash.
	// TestALinkNeverOpensSomeOtherSession is G1, the part that made the defect
	// dangerous rather than merely wrong: a link must not be *reinterpreted* into a
	// valid but different conversation. Each of these is a session that a naive
	// split would turn into another one.
	// Four segments is not a session link: an id containing a slash arrives as
	// one escaped segment, so this is a malformed link and must be refused.
	// A link with no id must not open the source's first session.
	// TestBothLinkFormsStillWork is G2: roost://settings puts the verb in the host
	// and roost://session/... puts it in the path. Reading the escaped path must not
	// lose the host form, which is what the notification and the tray menu use.
	// TestASessionLinkOpensThroughTheSameGuardAsAClick is G3: the link path must go
	// through open(), so an unsaved draft still blocks it and a request-panel edit is
	// not silently abandoned.
	// An unsaved draft whose store write fails: switching must be refused, and a
	// link is a switch like any other. The write is made to fail by pointing the
	// store at a path whose directory cannot be created.
	// HandleURL reports "understood", but the target must not have moved.
	[]core.SessionKey{{Source: "a/b", ID: "x/y"}, {Source: "hermes", ID: "w4G:p1"}, {Source: "s p a c e", ID: "i d"}, {Source: "pct%25", ID: "hash#tag"}, {Source: "q?mark", ID: "amp&ersand"}} {
		a.hasSel.Set(false)
		link := SessionURL(k)
		if !a.HandleURL(link) {
			t.Errorf("%s was refused", link)
			continue
		}
		if a.selected.Get() != k {
			t.Errorf("%s opened %+v, want %+v", link, a.selected.Get(), k)
		}
	}
}

func TestALinkNeverOpensSomeOtherSession(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	if a.HandleURL("roost://session/src/one/two") {
		t.Error("a four-segment link was accepted as a session")
	}
	before := a.selected.Get()
	if a.HandleURL("roost://session/onlysource") {
		t.Error("a session link with no id was accepted")
	}
	if a.selected.Get() != before {
		t.Errorf("a refused link moved the selection: %+v -> %+v", before, a.selected.Get())
	}
}

func TestBothLinkFormsStillWork(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	if !a.HandleURL("roost://settings") || a.screen.Get() != ScreenSettings {
		t.Errorf("roost://settings did not open settings (screen=%v)", a.screen.Get())
	}
	a.screen.Set(ScreenChat)
	if !a.HandleURL("roost://search?q=upload") || !a.palette.open || a.palette.query.Get() != "upload" {
		t.Errorf("roost://search?q= does not search (open=%v q=%q)", a.palette.open, a.palette.query.Get())
	}
	a.closePalette()
	if !a.HandleURL("roost://open") {
		t.Error("roost://open was refused")
	}
}

func TestASessionLinkOpensThroughTheSameGuardAsAClick(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	g := a.groups()
	first, second := g[0].Rows[0].Session.Key(), g[2].Rows[0].Session.Key()
	a.open(first)
	waitLoad(t, a)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skip("cannot make a read-only directory here")
	}
	t.Cleanup(func() {
		os.Chmod(dir, 0o700)
	})
	a.local = store.OpenLocal(filepath.Join(dir, "blocked", "local.json"))
	a.composer.Set("KEEP THIS")
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	if a.HandleURL(SessionURL(second)) {
	}
	if a.selected.Get() != first {
		t.Errorf("a link moved away from a session with an unsaved draft: %+v -> %+v", first, a.selected.Get())
	}
	if a.composer.Get() != "KEEP THIS" {
		t.Errorf("a refused link changed the draft: %q", a.composer.Get())
	}
}
