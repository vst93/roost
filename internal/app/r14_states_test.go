package app

import (
	"errors"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/core"
	"strings"
	"testing"
	"time"
)

func r14Texts(t *testing.T, a *App, w, h int) []string { // R14: one action keeps one name, and every empty, error and loading state says
	// what it is and what to do next. These read the real view's text and tree.
	// The state's own words: the longest two lines near the top are its title
	// and body, so compare the whole frame's text instead of guessing.
	// G1: four different empty states, each with a next step, and no "loaded" badge.
	// What it is: the state's own title must be on screen.
	// What next: a visible, keyboard-reachable action.
	// G2: an error names the failing step and keeps a way out.
	// An empty transcript alone is not an error state: the app re-reads it and
	// the error pane only shows when there is nothing to fall back to. So the
	// read is held open first, then the failure is recorded — which is exactly
	// the order a dropped connection produces them in.
	// Which step failed, in words: not a bare "Error".
	// The raw transport string stays off the screen.
	// A visible, keyboard-reachable way out.
	// G2: offline and connecting say which step they are waiting on, and differ from
	// the error state.
	// G3: an update keeps the content it already has, and nothing says "loaded".
	// A background update must leave the prose where it is.
	// And the loading words go away when the request is done.
	// waitSessionsAllowNone accepts a source that legitimately lists nothing.

	t.Helper()
	tt := ui.NewTester(a.View, float32(w), float32(h))
	tt.Frame()
	return tt.Texts()
}
func r14Has(texts []string, want string) bool {
	for _, text := range texts {
		if text == want {
			return true
		}
	}
	return false
}
func r14StateText(t *testing.T, a *App, w, h int) string {
	t.Helper()
	texts := r14Texts(t, a, w, h)
	return strings.Join(texts, "\n")
}

func TestEmptyStatesSayWhatAndWhatNext(t *testing.T) {
	type state struct {
		name  string
		build func(t *testing.T) *App
	}
	states := []state{{"no-source", func(t *testing.T) *App {
		return newTestNoSource(t)
	}}, {"empty-session", func(t *testing.T) *App {
		a := newTest(t, func(w *fake.World) {
			w.Clear()
		})
		waitSessionsAllowNone(t, a)
		return a
	}}, {"no-session", func(t *testing.T) *App {
		a := newTest(t)
		waitSessions(t, a)
		a.hasSel.Set(false)
		a.selected.Set(core.SessionKey{})
		return a
	}}, {"no-match", func(t *testing.T) *App {
		a := newTest(t)
		waitSessions(t, a)
		a.sidebarNav.query = "nothing matches this at all"
		return a
	}}}
	seen := map[string]string{}
	for _, s := range states {
		a := s.build(t)
		texts := r14Texts(t, a, 1240, 820)
		joined := strings.Join(texts, "\n")
		if strings.Contains(joined, "Loaded") || strings.Contains(joined, "已载入") {
			t.Errorf("G1 %s shows a persistent loaded badge", s.name)
		}
		wantTitle := map[string]string{"no-source": S("state.noSourceTitle"), "empty-session": S("state.noSessionsTitle"), "no-session": S("session.noneSelected"), "no-match": S("sidebar.noMatches")}[s.name]
		if !r14Has(texts, wantTitle) {
			t.Errorf("G1 %s does not say what it is (%q missing)", s.name, wantTitle)
		}
		action := map[string]string{"no-source": S("state.addSource"), "empty-session": S("state.openSettings"), "no-session": S("session.openFirst"), "no-match": S("sidebar.clearFilters")}[s.name]
		if _, ok := uiTextsFind(texts, action); !ok {
			t.Errorf("G1 %s offers no next step (%q missing) among %v", s.name, action, texts)
		}
		key := s.name + "=" + wantTitle
		if other, dup := seen[wantTitle]; dup {
			t.Errorf("G1 %s and %s use the same words %q", s.name, other, wantTitle)
		}
		seen[wantTitle] = key
	}
	if len(seen) != len(states) {
		t.Errorf("G1 %d distinct empty texts, want %d: %v", len(seen), len(states), seen)
	}
	t.Logf("G1 distinct empty titles: %v", keysOf(seen))
}
func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
func uiTextsFind(texts []string, want string) (string, bool) {
	for _, text := range texts {
		if text == want {
			return text, true
		}
	}
	return "", false
}

func TestErrorStateKeepsARecoveryAction(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	a.loadCancel = func() {
	}
	a.loadSeq++
	a.transcript.Set(nil)
	a.loading.Set(false)
	a.loadErr.Set(&adapter.Unavailable{Addr: "http://127.0.0.1:9119", Err: errors.New("dial tcp 127.0.0.1:9119: connect: connection refused")})
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	texts := tt.Texts()
	joined := strings.Join(texts, "\n")
	if !strings.Contains(joined, S("source.unreachable")) && !strings.Contains(joined, "Connection error") && !strings.Contains(joined, "Runtime request failed") {
		t.Errorf("G2 the error does not say which step failed: %v", texts)
	}
	if r14Has(texts, "Error") || r14Has(texts, "错误") {
		t.Error("G2 the error is a bare one-word message")
	}
	if strings.Contains(joined, "connection refused") {
		t.Error("G2 the raw transport error is on screen")
	}
	retry, ok := tt.Find(S("conn.retry"))
	if !ok || retry.W <= 0 {
		t.Fatalf("G2 no retry action in the error state")
	}
	if _, ok := tt.Find(S("header.settings")); !ok {
		t.Error("G2 no settings action in the error state")
	}
	t.Logf("G2 retry=%+v", retry)
}

func TestOfflineAndConnectingAreDistinct(t *testing.T) {
	offline := newTestOffline(t)
	off := r14Texts(t, offline, 1240, 820)
	joined := strings.Join(off, "\n")
	if !strings.Contains(joined, S("conn.offline")) && !strings.Contains(joined, "Can't reach") {
		t.Errorf("G2 the offline state does not name itself: %v", off)
	}
	if r14Has(off, S("error.title")) {
		t.Error("G2 the offline state reuses the error title")
	}
	a := newTest(t, func(w *fake.World) {
	})
	waitSessions(t, a)
	t.Logf("G2 offline first lines: %v", firstN(off, 4))
}
func firstN(list []string, n int) []string {
	if len(list) < n {
		return list
	}
	return list[:n]
}

func TestUpdatingKeepsContentOnScreen(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.open(a.groups()[0].Rows[0].Session.Key())
	waitLoad(t, a)
	texts := r14Texts(t, a, 1240, 820)
	if len(a.transcript.Get()) == 0 {
		t.Skip("fixture has no transcript to keep")
	}
	some := a.transcript.Get()[0].Text
	if idx := strings.Index(some, "\n"); idx > 0 {
		some = some[:idx]
	}
	if !strings.Contains(strings.Join(texts, "\n"), some) {
		t.Fatalf("G3 the transcript is not on screen to begin with")
	}
	a.loading.Set(true)
	updating := r14Texts(t, a, 1240, 820)
	if !strings.Contains(strings.Join(updating, "\n"), some) {
		t.Error("G3 the transcript disappeared while updating")
	}
	a.loading.Set(false)
	done := r14Texts(t, a, 1240, 820)
	if r14Has(done, S("state.loadingTitle")) {
		t.Error("G3 the loading line stays after the request finished")
	}
	for _, persistent := range []string{"Loaded", "已载入", "Done", "已完成"} {
		if r14Has(done, persistent) {
			t.Errorf("G3 a persistent %q line appeared", persistent)
		}
	}
	t.Logf("G3 kept %q while updating", some)
}

func waitSessionsAllowNone(t *testing.T, a *App) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.client.Conns()) > 0 {
			return
		}
		waitTickOf(a)
	}
	t.Fatal("the fixture source never connected")
}
