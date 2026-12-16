package app

import (
	"errors"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShots(t *testing.T) {
	dir := os.Getenv("ROOST_SHOTS")
	if dir == "" {
		t.Skip("set ROOST_SHOTS to write the screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct // TestShots writes the window at a few sizes and themes, which is how the
	// layout is reviewed without a GPU: the tester draws the same frames the window
	// does. Set ROOST_SHOTS to a directory to keep them.
	// top starts the transcript at its beginning instead of its end, which
	// is the only way to see how a person's own message is drawn: a chat
	// follows its end, so the top is off-screen by default.
	// A title far longer than any real one, at the width where the header
	// has least room: the buttons must stay whole.
	// A reply caught mid-arrival: the progress cue and the folded tool rows
	// are the two places the app moves at all.
	// The same moment with Reduce Motion on: the words and static dots stay.
	// Nothing to show, five ways, each its own state and its own picture:
	// nothing configured, a source that cannot be reached, a connected
	// source reporting no sessions, a session with no messages, and no
	// session chosen.
	// Capability-limited sources connect normally; neither has a draft.
	// The same scenes with the window's material on. The sidebar floats on
	// the desktop, and the composer and the palette float on the sidebar
	// and the transcript; a picture of the app with no material is a
	// picture of the platform that has none, which is not the only one it
	// ships to.
	// A "-glass" scene is the same scene with the window's material on: the
	// one path no screenshot had ever taken. The suffix is stripped here
	// rather than repeated in every switch, so a scene cannot end up staged
	// differently just because it is also photographed on the material.
	// A cleared or unreachable source has no sessions to wait for: waiting
	// would time out on the very state being photographed.
	// Use a settled session without pending approvals, not an offline
	// source or a manually fabricated read-only connection snapshot.
	// Finish any automatic refresh before replacing its history with a fixed search fixture.
	// A load still in flight would land when the frame runs and replace
	// the staged transcript with the session's own (one turn, so no
	// rail), which is why this scene used to fail intermittently.
	// A load still in flight would land when the frame runs and overwrite
	// this state (without a window, its callback is queued for the frame),
	// so the scene is only staged once nothing is pending.
	// Transcript-load failure, distinct from a source failing its first List.
	// A session open with nothing in it: the copy that used to be shown
	// when no session was chosen at all. The staged transcript must not be
	// replaced by a load that was still in flight.
	// Open the folded tool call so the transcript shows both states at
	// once: an expanded disclosure and a reply still being written.
	// Keep the in-progress frame stable while the renderer settles.
	// What the picture must contain, not only that it was written. A glass
	// variant is held to the same words as the scene it mirrors: turning
	// the material on must not change what the window says.
	{
		name   string
		w, h   int
		dark   bool
		lang   i18n.Lang
		open   bool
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
		{"find-highlight-dark", 1240, 820, true, i18n.EN, true, true, 300 * time.Millisecond},
		{"palette-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"palette-light", 1240, 820, false, i18n.EN, true, false, 300 * time.Millisecond},
		{"filters-light", 1240, 820, false, i18n.EN, true, false, 300 * time.Millisecond},
		{"turns-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"settings-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"settings-narrow", 640, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"error-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"loading-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"header-long-narrow", 640, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"streaming-dark", 1240, 820, true, i18n.EN, true, false, 0},
		{"streaming-still", 1240, 820, true, i18n.EN, true, false, 0},
		{"no-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"offline-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"connected-empty-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"empty-session-dark", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"no-session-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"offline-source-narrow", 640, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"connecting-source-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"readonly-dark", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"readonly-dark-zh", 1240, 820, true, i18n.ZH, false, false, 300 * time.Millisecond},
		{"wide-dark-glass", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"conversation-dark-glass", 1240, 820, true, i18n.EN, true, true, 300 * time.Millisecond},
		{"palette-dark-glass", 1240, 820, true, i18n.EN, true, false, 300 * time.Millisecond},
		{"settings-dark-glass", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"no-session-dark-glass", 1240, 820, true, i18n.EN, false, false, 300 * time.Millisecond},
		{"wide-light-glass", 1240, 820, false, i18n.EN, true, false, 300 * time.Millisecond},
	}
	for _, c := range cases {
		scene := strings.TrimSuffix(c.name, "-glass")
		vib := strings.HasSuffix(c.name, "-glass")
		readonly := scene == "readonly-dark" || scene == "readonly-dark-zh"
		var tweaks []func(*fake.World)
		if readonly {
			tweaks = append(tweaks, func(w *fake.World) {
				w.Limited = core.CapList | core.CapRead
			})
		}
		if scene == "connected-empty-dark" {
			tweaks = append(tweaks, func(w *fake.World) {
				w.Clear()
			})
		}
		if scene == "header-long-narrow" {
			tweaks = append(tweaks, func(w *fake.World) {
				w.Retitle("s1", "Fix the flaky upload test that fails about one run in five on CI only")
			})
		}
		var a *App
		switch scene {
		case "no-source-dark":
			a = newTestNoSource(t)
		case "offline-source-dark", "offline-source-narrow":
			a = newTestOffline(t)
		case "connecting-source-dark":
			a = newTestWith(t, func(core.Source) (adapter.Adapter, error) {
				return blockingAdapter{}, nil
			})
		default:
			a = newTest(t, tweaks...)
		}
		i18n.Set(c.lang)
		a.pal = Dark()
		if !c.dark {
			a.pal = Light()
		}
		a.theme = a.pal.Theme(c.dark)
		a.applyMarkdown()
		if scene != "connected-empty-dark" && scene != "no-source-dark" && scene != "offline-source-dark" && scene != "offline-source-narrow" && scene != "connecting-source-dark" {
			waitSessions(t, a)
		}
		if scene == "connected-empty-dark" {
			waitConnState(t, a, "demo", client.StateConnected)
		}
		if c.open {
			g := a.groups()
			a.open(g[0].Rows[0].Session.Key())
			waitLoad(t, a)
		}
		if c.top {
			a.following.Set(false)
			// The list is made by the view; a scene that asks for the top
			// before a frame has built it has nothing to scroll yet.
			if a.list != nil {
				a.list.ScrollTo(0, s.Start)
			}
		}
		switch scene {
		case "readonly-dark", "readonly-dark-zh":
			waitConnState(t, a, "demo", client.StateConnected)
			a.open(core.SessionKey{Source: "demo", ID: "s4"})
			waitLoad(t, a)
			if a.loadErr.Get() != nil || len(a.transcript.Get()) == 0 {
				t.Fatalf("%s: transcript did not load: %v", c.name, a.loadErr.Get())
			}
			if a.capsOf(a.selected.Get()) != core.CapList|core.CapRead || !a.connected(a.selected.Get()) {
				t.Fatalf("%s: source is not connected with read-only capabilities", c.name)
			}
			if a.composer.Get() != "" || a.local.Get(a.selected.Get()).Draft != "" {
				t.Fatalf("%s: the read-only fixture has a draft", c.name)
			}
			t.Logf("%s: source=%s session=%s connected=true caps=CapList|CapRead draft=empty", c.name, a.selected.Get().Source, a.selected.Get().ID)
		case "palette-dark", "palette-light":
			a.hasSel.Set(false)
			a.setSidebarQuery("upload")
			a.runSidebarSearch("upload")
			time.Sleep(400 * time.Millisecond)
		case "filters-light":
			a.sidebarNav.panel.Set(true)
		case "find-highlight-dark":
			a.drainPending()
			if a.loadCancel != nil {
				a.loadCancel()
				a.loadSeq++
			}
			a.transcriptMore.Set(false)
			a.loading.Set(false)
			a.transcript.Set([]core.Event{{ID: "find-user", Kind: core.EventMessage, Role: core.RoleUser, Text: "Find needle in the report."}, {ID: "find-assistant", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "# Findings\n\nThe **needle** remains visible in the report."}})
			a.searching.Set(true)
			a.query.Set("needle")
			a.reindexFind()
			// The bar shows the match it is on: the first one, as pressing
			// Enter in the bar does.
			if len(a.findMatches) > 0 {
				a.findID = a.transcript.Peek()[a.findMatches[0]].ID
				a.findIndex = 0
			}
			a.stepFind(1)
			a.stepFind(1)
		case "turns-dark":
			a.drainPending()
			if a.loadCancel != nil {
				a.loadCancel()
				a.loadSeq++
				a.loadCancel = nil
			}
			a.loading.Set(false)
			a.transcript.Set([]core.Event{{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "Check the build output"}, {ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "The build did not finish.\n\n```text\nCommand failed with exit code 1\n" + strings.Repeat("  Build diagnostic\n", 10) + "```"}, {ID: "u2", Kind: core.EventMessage, Role: core.RoleUser, Text: "What should I try next?"}, {ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "Review the configuration, then retry the build."}})
		case "error-dark":
			a.drainPending()
			a.loadErr.Set(&adapter.Unavailable{Addr: "http://127.0.0.1:9119", Err: errors.New("dial tcp 127.0.0.1:9119: connect: connection refused")})
		case "loading-dark":
			a.drainPending()
			a.loading.Set(true)
		case "empty-session-dark":
			a.drainPending()
			a.loading.Set(false)
			a.transcript.Set(nil)
		case "no-session-dark":
			a.drainPending()
			a.loading.Set(false)
			a.hasSel.Set(false)
			a.transcript.Set(nil)
		case "streaming-dark", "streaming-still":
			a.open(core.SessionKey{Source: "demo", ID: "s2"})
			waitLoad(t, a)
			prevTool := false
			for _, e := range a.transcript.Get() {
				if e.Kind == core.EventTool {
					a.folded[e.ID] = true
				}
				if toolGroupable(e) {
					if !prevTool {
						a.folded["group:"+e.ID] = true
					}
					prevTool = true
				} else {
					prevTool = false
				}
			}
			a.preview.Set(&core.Event{Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, Text: "I've noted that. Here is what I would do next:"})
		case "settings-dark", "settings-narrow":
			a.openSettings()
			a.editSource(core.Source{ID: "s1", Kind: core.KindHermes, Name: "Laptop", Addr: "https://hermes.example.com"})
		}
		tt := ui.NewTester(a.View, float32(c.w), float32(c.h))
		tt.SetVibrancy(vib)
		if scene == "streaming-still" {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		}
		tt.Frame()
		tt.Advance(c.settle)
		tt.Frame()
		if scene == "turns-dark" {
			if err := tt.Click(S("turn.title")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if readonly {
			for _, key := range []string{"settings.readonly", "composer.readonlyHint"} {
				r, ok := tt.Find(i18n.S(key))
				if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > float32(c.w) || r.Y+r.H > float32(c.h) {
					t.Fatalf("%s: %s is missing or outside the window: %+v", c.name, key, r)
				}
			}
			for _, key := range []string{"header.new", "composer.label", "composer.send"} {
				if _, ok := tt.Find(i18n.S(key)); ok {
					t.Fatalf("%s: read-only view offers %s", c.name, key)
				}
			}
		}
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
		checkShot(t, scene, tt, c.w, c.h)
		checkShotGeometry(t, c.name, tt, a.pal, c.w, c.h)
	}
}
