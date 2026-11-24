package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The three glass layers are a gate, not a palette (contract §2.1, M238-U4).
//
// The theme gained its `Glass` struct and three layers in M154-U1, and by the
// time this round started two of the three had readers: `paneLayer` behind the
// sidebar and `cardLayer` behind every row. `liquidLayer` — the third layer, the
// one the contract reserves for primary actions and the open row — had **zero**
// readers for eighty-plus commits. A token nobody reads is a decision nobody
// made: the primary button was a flat `accent` rectangle and the open row was a
// flat `selected` one, so the window had two layers of glass and one painted
// rectangle.
//
// Four rules, each one a way that regressed before:
//
//  1. the three layers' alpha and corner radius stay inside the contract's
//     ranges (§2.1: L1 alpha 0.55–0.72, L2 0.40–0.60, L3 the 0.72 mask);
//  2. every layer is read by at least one style, and every layer-dependent
//     style reads it through `fill(layer, tint)` — not by writing a colour;
//  3. only `app/theme/theme.asuka` may call `fill(` or write a translucent hex
//     literal (`#RRGGBBAA`): the layers are the only place a surface is tinted;
//  4. nothing in `app/` may say `blur`, `backdrop` or call a shadow: on Linux
//     GTK the platform exposes a material, not a blur radius, so code that
//     claimed one would be a claim the screen cannot keep (DESIGN.md §1).
var (
	// `app/` is the window; `build/` holds the SDK's own .asuka sources (a
	// vendor copy that has every right to write its own colours) and `probes/`
	// are one-off experiments, so neither is part of this contract.
	glassRoot = filepath.Join("..", "..", "app")
	// `pub let paneLayer = Glass(rim: #FFFFFF2E, shade: #00000026, alpha: 0.62, radius: 16)`
	glassLayer = regexp.MustCompile(`(?m)^pub let (\w+Layer) = Glass\(rim: #[0-9A-Fa-f]{8}, shade: #[0-9A-Fa-f]{8}, alpha: ([0-9.]+), radius: ([0-9.]+)\)`)
	// `pub style name {` … the block's body is scanned for `fill(`.
	glassStyle = regexp.MustCompile(`(?m)^pub style (\w+) \{`)
	// A translucent colour written anywhere: eight hex digits, the alpha form.
	glassAlphaHex = regexp.MustCompile(`#[0-9A-Fa-f]{8}\b`)
	// The three names the contract gives, with the alpha range each must keep.
	glassContract = map[string][2]float64{
		"paneLayer":   {0.55, 0.72}, // L1: 窗格
		"cardLayer":   {0.40, 0.60}, // L2: 卡片 / 行 / 输入框
		"liquidLayer": {0.60, 0.80}, // L3: 液态玻璃（契约的遮罩 0.72）
	}
)

func glassFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(glassRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "dist" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".asuka") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.Join("..", ".."), path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(src)
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	return out
}

// TestTheThreeGlassLayersKeepTheContractsAlpha is rule 1.
func TestTheThreeGlassLayersKeepTheContractsAlpha(t *testing.T) {
	files := glassFiles(t)
	theme, ok := files["app/theme/theme.asuka"]
	if !ok {
		t.Fatal("app/theme/theme.asuka is missing")
	}
	found := 0
	for _, m := range glassLayer.FindAllStringSubmatch(theme, -1) {
		name, alphaStr, radiusStr := m[1], m[2], m[3]
		want, known := glassContract[name]
		if !known {
			t.Errorf("%s: not one of the contract's three layers (pane / card / liquid)", name)
			continue
		}
		found++
		alpha, err := strconv.ParseFloat(alphaStr, 64)
		if err != nil {
			t.Errorf("%s: alpha %q is not a number", name, alphaStr)
			continue
		}
		if alpha < want[0] || alpha > want[1] {
			t.Errorf("%s: alpha %v is outside the contract's %v–%v", name, alpha, want[0], want[1])
		}
		radius, err := strconv.ParseFloat(radiusStr, 64)
		if err != nil {
			t.Errorf("%s: radius %q is not a number", name, radiusStr)
			continue
		}
		// The contract's corners: L1 16, L2 8–12, L3 16. Nothing below 8 — a
		// surface under a 44-point control with a 4-point corner reads as a
		// label, not as a surface.
		if radius < 8 || radius > 24 {
			t.Errorf("%s: radius %v is outside the contract's 8–24", name, radius)
		}
	}
	if found != 3 {
		t.Fatalf("want the contract's three glass layers in app/theme/theme.asuka, found %d", found)
	}
}

// TestEveryGlassLayerHasAReader is rule 2: a layer with no style reading it is a
// token nobody uses, which is how `liquidLayer` sat unused for eighty commits.
func TestEveryGlassLayerHasAReader(t *testing.T) {
	files := glassFiles(t)
	theme := files["app/theme/theme.asuka"]
	// Split the theme into style blocks so a `fill(` can be attributed.
	styles := map[string]string{}
	locs := glassStyle.FindAllStringSubmatchIndex(theme, -1)
	for i, loc := range locs {
		end := len(theme)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		name := theme[loc[2]:loc[3]]
		styles[name] = theme[loc[1]:end]
	}
	readers := map[string][]string{}
	for name, body := range styles {
		for _, m := range regexp.MustCompile(`fill\((\w+),`).FindAllStringSubmatch(body, -1) {
			readers[m[1]] = append(readers[m[1]], name)
		}
	}
	for layer := range glassContract {
		if len(readers[layer]) == 0 {
			t.Errorf("%s is declared and no style reads it (contract §2.1: three layers, three owners)", layer)
		}
	}
	// The third layer is the one this round gave an owner: the primary action
	// and the open row. Named here so a later refactor that folds `liquid` back
	// into `card` fails instead of quietly returning to two layers.
	for _, name := range []string{"liquid", "chosen"} {
		body, ok := styles[name]
		if !ok {
			t.Errorf("style %s is gone: L3's owner (primary action, open row) is a contract item", name)
			continue
		}
		if !strings.Contains(body, "fill(liquidLayer,") {
			t.Errorf("style %s does not paint liquidLayer: L3 is the layer for primary actions and the open row", name)
		}
	}
}

// TestOnlyTheThemeTintsASurface is rule 3.
func TestOnlyTheThemeTintsASurface(t *testing.T) {
	for path, src := range glassFiles(t) {
		if path == "app/theme/theme.asuka" {
			continue
		}
		for i, line := range strings.Split(src, "\n") {
			code := line
			if idx := strings.Index(code, "//"); idx >= 0 {
				code = code[:idx]
			}
			if strings.Contains(code, "fill(") {
				t.Errorf("%s:%d writes a layer fill: call a style (`theme.pane` / `theme.card` / `theme.liquid`)", path, i+1)
			}
			if glassAlphaHex.MatchString(code) {
				t.Errorf("%s:%d writes a translucent colour: the three layers are the only tinted surfaces", path, i+1)
			}
		}
	}
}

// TestThePrimaryActionUsesTheThirdLayer is rule 2 from the consumer's side: the
// eight primary buttons in the window all come from one component, so the layer
// is attached there and not at eight call sites (which is how three of them
// would keep the old flat fill).
func TestThePrimaryActionUsesTheThirdLayer(t *testing.T) {
	files := glassFiles(t)
	controls, ok := files["app/icons/controls.asuka"]
	if !ok {
		t.Fatal("app/icons/controls.asuka is missing")
	}
	// The prominent button has two looks since M246-U12 and both are the theme's
	// call, not a call site's: `liquid` while it can be pressed, `offPrimary`
	// (the quiet fill, docs/DESIGN.md §4) while it cannot. What must not come
	// back is a primary that picks its own fill, or a third look.
	for _, want := range []string{"theme.liquid", "theme.offPrimary"} {
		if !strings.Contains(controls, want) {
			t.Errorf("the prominent button no longer takes %s: the two looks of a "+
				"primary action are the theme's", want)
		}
	}
	// And the flat accent fill it replaced must not come back beside it.
	if strings.Contains(controls, "if prominent { .accent }") {
		t.Error("a primary action paints a flat accent again: the liquid layer is what makes it a surface")
	}
}

// TestNoSurfaceClaimsABlur is rule 4: the report may say the platform has no
// blur; the code may not pretend otherwise.
func TestNoSurfaceClaimsABlur(t *testing.T) {
	banned := []string{"backdrop-filter", "backdropFilter", "blur(", "dropShadow", "boxShadow"}
	for path, src := range glassFiles(t) {
		for _, word := range banned {
			if strings.Contains(src, word) {
				t.Errorf("%s contains %q: Linux GTK has a material, not a blur radius (DESIGN.md §1)", path, word)
			}
		}
	}
}
