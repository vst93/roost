package app

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

// TestShots writes the window at a few sizes and themes, which is how the
// layout is reviewed without a GPU: the tester draws the same frames the window
// does. Set ROOST_SHOTS to a directory to keep them.
func TestShots(t *testing.T) {
	dir := os.Getenv("ROOST_SHOTS")
	if dir == "" {
		t.Skip("set ROOST_SHOTS to write the screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		w, h int
		dark bool
		lang i18n.Lang
		open bool
		// top starts the transcript at its beginning instead of its end, which
		// is the only way to see how a person's own message is drawn: a chat
		// follows its end, so the top is off-screen by default.
		top    bool
		settle time.Duration
	}{
		{"wide-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"wide-light", 1240, 820, false, i18n.EN, true, false, 300 * time.Millisecond},
		{"wide-dark-zh", 1240, 820, true, i18n.ZH, true, false, 300 * time.Millisecond},
		{"narrow-dark", 640, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"conversation-dark", 1240, 820, true, i18n.EN, true, true, 300 * time.Millisecond},
		{"conversation-light", 1240, 820, false, i18n.EN, true, true, 300 * time.Millisecond},
		{"conversation-narrow", 640, 820, true, i18n.EN, true, true, 300 * time.Millisecond},
		{"palette-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"settings-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"settings-narrow", 640, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"error-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"loading-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		// A title far longer than any real one, at the width where the header
		// has least room: the buttons must stay whole.
		{"header-long-narrow", 640, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		// A reply caught mid-arrival: the progress cue and the folded tool rows
		// are the two places the app moves at all.
		{"streaming-dark", 1240, 820, true, i18n.EN, true, false, 0},
		// The same moment with Reduce Motion on: the words stay, the spinner
		// goes, and every transition is instant.
		{"streaming-still", 1240, 820, true, i18n.EN, true, false, 0},
		// Nothing to show, five ways, each its own state and its own picture:
		// nothing configured, a source that cannot be reached, a connected
		// source reporting no sessions, a session with no messages, and no
		// session chosen.
		{"no-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"offline-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"connected-empty-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"empty-session-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"no-session-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"offline-source-narrow", 640, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"connecting-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
	}
	for _, c := range cases {
		var tweaks []func(*fake.World)
		if c.name == "connected-empty-dark" {
			tweaks = append(tweaks, func(w *fake.World) { w.Clear() })
		}
		if c.name == "header-long-narrow" {
			tweaks = append(tweaks, func(w *fake.World) {
				w.Retitle("s1", "Fix the flaky upload test that fails about one run in five on CI only")
			})
		}
		var a *App
		switch c.name {
		case "no-source-dark":
			a = newTestNoSource(t)
		case "offline-source-dark", "offline-source-narrow":
			a = newTestOffline(t)
		case "connecting-source-dark":
			a = newTestWith(t, func(core.Source) (adapter.Adapter, error) { return blockingAdapter{}, nil })
		default:
			a = newTest(t, tweaks...)
		}
		i18n.Set(c.lang)
		a.pal = Dark()
		if !c.dark {
			a.pal = Light()
		}
		a.theme = a.pal.Theme(c.dark)
		a.md.Theme = a.markdownTheme()
		// A cleared or unreachable source has no sessions to wait for: waiting
		// would time out on the very state being photographed.
		if c.name != "connected-empty-dark" && c.name != "no-source-dark" && c.name != "offline-source-dark" && c.name != "offline-source-narrow" && c.name != "connecting-source-dark" {
			waitSessions(t, a)
		}
		if c.name == "connected-empty-dark" {
			waitConnState(t, a, "demo", client.StateConnected)
		}
		if c.open {
			g := a.groups()
			a.open(g[0].Rows[0].Session.Key())
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) && a.loading {
				time.Sleep(5 * time.Millisecond)
			}
		}
		if c.top {
			a.following = false
			a.list.FollowEnd = false
			a.list.ScrollTo(0, ui.Start)
		}
		switch c.name {
		case "palette-dark":
			a.openPalette()
			a.palette.query = "upload"
			a.searchAll("upload")
			time.Sleep(400 * time.Millisecond)
		case "error-dark":
			// Transcript-load failure, distinct from a source failing its first List.
			a.loadErr = &adapter.Unavailable{
				Addr: "http://127.0.0.1:9119",
				Err:  errors.New("dial tcp 127.0.0.1:9119: connect: connection refused"),
			}
		case "loading-dark":
			a.loading = true
		case "empty-session-dark":
			// A session open with nothing in it: the copy that used to be shown
			// when no session was chosen at all.
			a.transcript = nil
		case "no-session-dark":
			a.hasSel = false
			a.transcript = nil
		case "streaming-dark", "streaming-still":
			// A session with no pending request, so the message is sent rather
			// than queued and the reply can be caught mid-arrival.
			g := a.groups()
			a.open(g[1].Rows[0].Session.Key())
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) && a.loading {
				time.Sleep(5 * time.Millisecond)
			}
			// Open the folded tool call so the transcript shows both states at
			// once: an expanded disclosure and a reply still being written.
			for _, e := range a.transcript {
				if e.Kind == core.EventTool {
					a.folded[e.ID] = true
				}
			}
			a.composer = "and what about the staging bucket?"
			a.send()
			time.Sleep(60 * time.Millisecond)
		case "settings-dark", "settings-narrow":
			a.openSettings()
			a.editSource(core.Source{ID: "s1", Kind: core.KindHermes, Name: "Laptop", Addr: "https://hermes.example.com"})
		}
		tt := ui.NewTester(a.View, c.w, c.h)
		if c.name == "streaming-still" {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		}
		tt.Frame()
		tt.Advance(c.settle)
		tt.Frame()
		f, err := os.Create(filepath.Join(dir, c.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
		t.Logf("%s: %d texts", c.name, len(tt.Texts()))
	}
}
