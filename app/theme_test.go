package main

// M154-U1: the three palettes and the glass tokens are a contract, not a taste
// (docs/refactor-roost-ui.md §2.1–§2.2). These tests are what hold the numbers:
// a palette edit that dims body copy, flattens the three surface steps, or
// renames a theme id fails here rather than in a screenshot nobody diffs.

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"
)

// palettes is every theme with the name the settings file uses, so a failure
// says which one.
var palettes = []struct {
	id      themeID
	palette Palette
}{
	{themeBlack, blackPalette},
	{themeWhite, whitePalette},
	{themeGray, grayPalette},
}

// TestThemeContrast is the contract's §2.2 table: 主文 ≥ 7:1, 次文 ≥ 4.5:1,
// 禁用 ≥ 3:1, each against the surface it is drawn on (the window and a panel).
func TestThemeContrast(t *testing.T) {
	for _, tc := range palettes {
		for _, surface := range []struct {
			name  string
			color ui.Color
		}{{"bg", tc.palette.Bg}, {"panel", tc.palette.Panel}, {"elevated", tc.palette.Elevated}} {
			if got := contrastRatio(tc.palette.Text, surface.color); got < 7 {
				t.Errorf("%s: body text on %s = %.2f:1, want ≥ 7:1", tc.id, surface.name, got)
			}
			if got := contrastRatio(tc.palette.Text2, surface.color); got < 4.5 {
				t.Errorf("%s: secondary text on %s = %.2f:1, want ≥ 4.5:1", tc.id, surface.name, got)
			}
			if got := contrastRatio(tc.palette.Text3, surface.color); got < 3 {
				t.Errorf("%s: disabled text on %s = %.2f:1, want ≥ 3:1", tc.id, surface.name, got)
			}
		}
		// The accent is the one filled control: its label must read on it.
		if got := contrastRatio(tc.palette.OnAccent, tc.palette.Accent); got < 4.5 {
			t.Errorf("%s: the accent's label = %.2f:1, want ≥ 4.5:1", tc.id, got)
		}
	}
}

// TestThemeSurfacesStep is §2.2's "白/灰主题下玻璃浅色叠层不能发灰发脏": the
// three surface steps must be visibly apart (≥ 4 levels of 255 on every
// channel), or the glass layers have nothing to sit on.
func TestThemeSurfacesStep(t *testing.T) {
	for _, tc := range palettes {
		steps := []struct {
			name string
			a, b ui.Color
		}{
			{"bg→panel", tc.palette.Bg, tc.palette.Panel},
			{"panel→elevated", tc.palette.Panel, tc.palette.Elevated},
		}
		for _, step := range steps {
			ar, ag, ab, _, ok := step.a.RGBA()
			br, bg, bb, _, ok2 := step.b.RGBA()
			if !ok || !ok2 {
				t.Fatalf("%s: %s is not an RGBA color", tc.id, step.name)
			}
			diff := max(absDiff(ar, br), absDiff(ag, bg), absDiff(ab, bb))
			if diff < 4 {
				t.Errorf("%s: %s differs by %d levels, want ≥ 4", tc.id, step.name, diff)
			}
		}
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a) - int(b)
	}
	return int(b) - int(a)
}

// TestThemeTokensAreSet: every token of every palette is a real color. The zero
// ui.Color is "the platform's default", which would paint a token as whatever
// the host likes — the one way a palette can silently lose a color.
func TestThemeTokensAreSet(t *testing.T) {
	for _, tc := range palettes {
		tokens := map[string]ui.Color{
			"Bg": tc.palette.Bg, "Panel": tc.palette.Panel, "Elevated": tc.palette.Elevated,
			"Hover": tc.palette.Hover, "Selected": tc.palette.Selected, "Hairline": tc.palette.Hairline,
			"Text": tc.palette.Text, "Text2": tc.palette.Text2, "Text3": tc.palette.Text3,
			"Accent": tc.palette.Accent, "OnAccent": tc.palette.OnAccent,
			"Working": tc.palette.Working, "Blocked": tc.palette.Blocked,
			"Done": tc.palette.Done, "Unknown": tc.palette.Unknown,
		}
		if len(tokens) != 15 {
			t.Fatalf("%s: %d tokens, want 15", tc.id, len(tokens))
		}
		for name, color := range tokens {
			if color == 0 {
				t.Errorf("%s: token %s is unset", tc.id, name)
			}
		}
	}
}

// TestThemeIDs: the settings file's words are the ids, an unknown word is the
// default, and the picker's index round-trips.
func TestThemeIDs(t *testing.T) {
	for i, id := range themeOrder {
		if got := themeIndex(id); got != i {
			t.Errorf("themeIndex(%q) = %d, want %d", id, got, i)
		}
		if got := themeAt(i); got != id {
			t.Errorf("themeAt(%d) = %q, want %q", i, got, id)
		}
	}
	if got := themeIDFor("chartreuse"); got != themeBlack {
		t.Errorf("an unknown theme = %q, want the default %q", got, themeBlack)
	}
	if got := themeIDFor("  Gray "); got != themeGray {
		t.Errorf("a padded theme = %q, want %q", got, themeGray)
	}
	if got := themeAt(99); got != themeBlack {
		t.Errorf("an out-of-range index = %q, want the default", got)
	}
}

// TestGlassLayers is §2.1's table: three layers, the alphas in their bands, the
// radii from the allowed set, and L3 without a blur.
func TestGlassLayers(t *testing.T) {
	layers := []struct {
		name  string
		glass Glass
		alpha [2]float32
		blur  float32
	}{
		{"L1 pane", glassPane, [2]float32{0.55, 0.72}, 24},
		{"L2 card", glassCard, [2]float32{0.40, 0.60}, 12},
		{"L3 liquid", glassLiquid, [2]float32{0.55, 0.72}, 0},
	}
	radii := map[float32]bool{8: true, 12: true, 16: true, 20: true}
	for _, layer := range layers {
		if layer.glass.Alpha < layer.alpha[0] || layer.glass.Alpha > layer.alpha[1] {
			t.Errorf("%s: alpha %v outside %v", layer.name, layer.glass.Alpha, layer.alpha)
		}
		if layer.glass.Blur != layer.blur {
			t.Errorf("%s: blur %v, want %v", layer.name, layer.glass.Blur, layer.blur)
		}
		if !radii[layer.glass.Radius] {
			t.Errorf("%s: radius %v is not one of 8/12/16/20", layer.name, layer.glass.Radius)
		}
		if layer.glass.Highlight == 0 {
			t.Errorf("%s: no rim highlight", layer.name)
		}
	}
	if glassMaskAlpha != 0.72 {
		t.Errorf("mask alpha = %v, want 0.72", glassMaskAlpha)
	}
}

// TestThemeSwitchAppliesAndPersists is the round's own acceptance: picking a
// theme in the settings panel changes the window in the same frame and writes
// the choice to roost's settings file, and the next start opens on it.
func TestThemeSwitchAppliesAndPersists(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	path := filepath.Join(t.TempDir(), "settings.json")
	cfg := appConfig{
		src:          fakeSource{},
		settings:     appSettings{},
		settingsPath: path,
		saveSettings: func(a appSettings) error { return saveSettings(path, a) },
	}
	var s *state
	a := uitest.Mount(t, func() ui.Node { s = newState(cfg); return s.root() },
		uitest.Platform(ui.PlatformMacOS))
	if theme != blackPalette {
		t.Fatalf("the first frame is not the default theme")
	}

	s.settingsOpen.Set(true)
	a.Settle()
	a.WaitFor(appearanceLabel)
	// The explanation is inline under the picker, not a tooltip (contract §5).
	a.WaitFor(appearanceNote)

	a.Select(themeGraySegment)
	if theme != grayPalette {
		t.Fatalf("after picking Gray the palette is not gray")
	}
	// The window really re-rendered with the new tokens: the section's own title
	// is drawn in the new body color.
	if got := a.Get(appearanceLabel).Int(ops.PropColor); ui.Color(got) != grayPalette.Text {
		t.Errorf("the title's color after the switch = %d, want gray text %d", got, grayPalette.Text)
	}

	saved, err := loadSettings(path)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	if saved.UI.Theme != string(themeGray) {
		t.Fatalf("saved theme = %q, want %q", saved.UI.Theme, themeGray)
	}

	// A restart: a new state over the saved document opens on gray, before the
	// first component builds.
	theme = blackPalette
	cfg2 := cfg
	cfg2.settings = saved
	theme = blackPalette
	s2 := newState(cfg2)
	_ = s2
	if theme != grayPalette {
		t.Fatalf("a restart did not open on the saved theme")
	}
	if got := s2.themeSel.Peek(); got != themeIndex(themeGray) {
		t.Fatalf("the picker's index after a restart = %d, want %d", got, themeIndex(themeGray))
	}
}

// TestThemeSwitchIsFast is the contract's "切换 ≤ 100ms 生效": the switch is one
// re-render of the window, and this measures it. The bound is generous for a
// test harness (the fake host mounts a few hundred views); the point of the
// assertion is that a switch is a render and not, say, a reload of the tree from
// the settings file.
func TestThemeSwitchIsFast(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(appConfig{src: fakeSource{}})
		return s.root()
	}, uitest.Platform(ui.PlatformMacOS))
	s.settingsOpen.Set(true)
	a.Settle()
	a.WaitFor(appearanceLabel)

	start := time.Now()
	a.Select(themeGraySegment)
	elapsed := time.Since(start)
	if elapsed > 100*time.Millisecond {
		t.Errorf("the theme switch took %v, want ≤ 100ms", elapsed)
	}
	if theme != grayPalette {
		t.Fatalf("the switch did not apply")
	}
	t.Logf("theme switch: %v", elapsed)
}

// TestWebThemePersists is the web build's half: a browser has no settings file,
// so the theme goes into the same store the hub does, and the next load reads it
// back. A store that refuses writes (a browser with storage blocked) must not
// take the window down with it.
func TestWebThemePersists(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	store := &fakeStore{}
	cfg := webConfig(getenvFrom(nil), store)
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(cfg)
		return s.root()
	}, uitest.Platform(ui.PlatformWeb))
	s.settingsOpen.Set(true)
	a.Settle()
	a.WaitFor(appearanceLabel)

	a.Select(themeWhiteSegment)
	if got := store.Get(themeKey); got != string(themeWhite) {
		t.Fatalf("stored theme = %q, want %q", got, themeWhite)
	}
	// The hub's keys are untouched: saving the appearance is not saving a hub.
	if got := store.Get(hubURLKey); got != "" {
		t.Fatalf("the theme save wrote the hub's URL: %q", got)
	}

	// A reload: a new config over the same store opens on white.
	theme = blackPalette
	s2 := newState(webConfig(getenvFrom(nil), store))
	if theme != whitePalette {
		t.Fatalf("a reload did not open on the saved theme")
	}
	if got := s2.themeSel.Peek(); got != themeIndex(themeWhite) {
		t.Fatalf("the picker's index after a reload = %d", got)
	}
}

// TestThemeSaveFailureIsNotFatal: a browser that refuses localStorage still gets
// the theme it picked, for this session.
func TestThemeSaveFailureIsNotFatal(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	store := failingStore{}
	cfg := webConfig(getenvFrom(nil), store)
	var s *state
	a := uitest.Mount(t, func() ui.Node {
		s = newState(cfg)
		return s.root()
	}, uitest.Platform(ui.PlatformWeb))
	s.settingsOpen.Set(true)
	a.Settle()
	a.Select(themeGraySegment)
	if theme != grayPalette {
		t.Fatalf("a refused save also refused the switch")
	}
}

// failingStore is a browser whose storage is blocked: every write fails, every
// read is empty.
type failingStore struct{}

func (failingStore) Get(string) string        { return "" }
func (failingStore) Set(string, string) error { return errNoStorage }

var errNoStorage = errors.New("this browser does not allow localStorage")

// TestAppearanceNoteTellsTheTruth: the line under the picker says where the
// choice is kept, and that is not the same place in both builds — the desktop
// writes roost's settings file, a browser has only its own storage. A note that
// named a file the browser cannot write would be the kind of small lie this
// project keeps out of the UI.
func TestAppearanceNoteTellsTheTruth(t *testing.T) {
	t.Cleanup(func() { theme = blackPalette })
	path := filepath.Join(t.TempDir(), "settings.json")
	var desktop *state
	uitest.Mount(t, func() ui.Node {
		desktop = newState(appConfig{src: fakeSource{}, settingsPath: path})
		return desktop.root()
	}, uitest.Platform(ui.PlatformMacOS))
	if got := desktop.appearanceNote(); got != appearanceNote {
		t.Fatalf("the desktop's note = %q, want %q", got, appearanceNote)
	}
	var web *state
	uitest.Mount(t, func() ui.Node {
		web = newState(webConfig(getenvFrom(nil), &fakeStore{}))
		return web.root()
	}, uitest.Platform(ui.PlatformWeb))
	if got := web.appearanceNote(); got != appearanceNoteWeb {
		t.Fatalf("the browser's note = %q, want %q", got, appearanceNoteWeb)
	}
	// And the picker really has one segment per theme, in themeOrder's order:
	// a fourth palette added to themeOrder without a word would show as a
	// nameless segment.
	if len(themeSegments) != len(themeOrder) {
		t.Fatalf("%d segments for %d themes", len(themeSegments), len(themeOrder))
	}
}
