# Icons

roost's own icon set. Hand-drawn SVG, embedded in the binary, no icon library.

## Origin

The interface had no icons: settings was the text `⚙  Settings`, back was `‹`,
bookmark was `☆`, and the header actions were `⌕ ⟳ + ⋯`. The characters came
from three different corners of Unicode, so the row read as a typo rather than
as controls. The set below replaces them.

The style was taken from the window the icons sit in rather than from a named
style: flat greyscale surfaces with no shadow or gradient, a 1.5-point hairline
as the only border, 6-point control radii, and body type at 11–17 points. That
gives **Classic** — even strokes, round caps and joins, true proportions, no
ornament — because everything else in the window is already that restrained.

## Rules

Measured in viewBox units on a 16-point canvas.

| Trait | Value |
|---|---|
| Canvas | `viewBox="0 0 16 16"`, one unit is one display pixel at 16px |
| Live area | 2–14 (12 units, ~80%), 2 units of air on every side |
| Construction | stroked paths, `fill="none"`; solid parts opt in with `fill="currentColor"` |
| Weight | `stroke-width="1.5"` on every icon, no exceptions |
| Ends and corners | `stroke-linecap="round"`, `stroke-linejoin="round"` |
| Tones | one tone: `currentColor` only; no gradients, no filters, no second colour |
| Detail | 1–6 elements per icon; no letters, no numbers |
| Optical | circles drawn slightly larger than squares; asymmetric shapes centred by mass |

**Sizes.** Drawn for 16px, which is the size the set is shown at. In the
sidebar and header actions the drawing is 16px inside a 34px square hit area;
on a phone's tab bar it is 22px on its own, because a tab is a drawing and not a
word (its name lives in `Label` and the Tooltip); a tool row's chevron is 9–11px
and reuses the 16px drawing rather than a second file.

**Colour.** Never set in the SVG. `Element.TextColor` on the icon, or the text
colour it inherits, decides it — the same file is muted grey in the sidebar and
white in the composer.

**Solid twins.** `star-outline` and `star-filled` are the same path; only
`fill` differs. The filled one marks a bookmark that exists.

**Drawn parts.** `sessions` is three rules with a bullet each, not a speech
bubble: the bubble was `chat`'s shape, so the two tab-bar drawings read alike.
`nest` is the mark from the application icon (`tools/icongen`):
a bowl seen from the side with one bird home. `queue` is three rules of
decreasing length, the conventional shape for a queue, not an arrow: an arrow
read as "send" next to the composer's arrow.

## Sizes

Shown at:

- 16px — header actions, sidebar footer, find bar, dialog close buttons.
- 22px — the phone tab bar, which carries drawings only.
- 9–11px — disclosure chevrons in tool rows and select triggers (the 16px
  drawing scaled down; the weight is not re-spaced for these, because the
  strokes stay legible at 0.75 of the grid and a second file would drift).
- 32px — the empty-state mark (`nest`, `alert`).

## Naming

Named after the object, not the feature: `gear` not `settings`, `star-outline`
not `bookmark-toggle`, `nest` not `empty-source`. Two names describe what they
look like rather than what they mean (`chevron-right`, `arrow-right`), because
the same drawing is used for more than one meaning — a chevron collapses a
group and opens a select; an arrow goes forward in history.

## How they are built

`internal/app/icons/*.svg` holds the drawings. `internal/app/icons.go` embeds
them with `go:embed` and parses each once into a `*ui.SVG`. `icon(name)` returns
one and panics on a name that is not embedded — a missing file is a build
mistake, not a runtime condition.

Two helpers wire them into controls:

- `iconButton(c, name, label)` — a button whose content is the drawing. `label`
  is the accessible name; an icon-only control is never nameless.
- `iconSquare(c, name, label, size)` — the same, in a square hit area. It exists
  because a button's height otherwise comes from its content, so an icon-only
  button given only a `Width` came out 30 tall beside 34-point neighbours.

## Gates

`internal/app/icons_test.go` holds four:

- `TestIconSetIsComplete` — every name the interface asks for is embedded.
- `TestIconsAreSixteenPointGrid` — 16-point canvas, 1.5 stroke, `currentColor`,
  no gradient or filter, on every file.
- `TestNoCharacterIconsLeftInTheUI` — no glyph is drawn as a mark in any string
  literal. It skips literals carrying a letter or digit, so the shortcut guide's
  `"↑ / ↓ / Enter"` (a key name, a word) is not a false positive.
- `TestEveryButtonHasAName` — walking the accessibility tree of the chat, empty,
  settings and help screens, no button is nameless and no name is punctuation
  only.

## Decisions

- **No icon library, and not useAnimations.** The request pointed at a React
  animation library; this window is mygo native UI, where `ui.Icon` takes one
  static SVG. Animated icons would need a renderer this binary does not have.
  The set is drawn instead, and motion stays where mygo can do it honestly:
  colour transitions, and the existing spinner.
- **Default static, no animated icons.** The brief asked for restraint with a
  few animated ones. Nothing earned animation: every action here is immediate,
  and a drawing that moves beside text that does not is noise. The loading state
  keeps its spinner, which is the one place motion carries information.
- **Text stays beside the icon** in the sidebar footer's settings row and the
  phone tab bar. Replacing those words with a bare drawing would make the two
  most-used entries a guess on first launch; the icon leads, the word explains.
- **`+ "Add a source"` became icon-over-label.** The plus was a character inside
  the label string, so it could not be styled, sized or hidden from screen
  readers independently of the words.

## Neighbours

Render new icons beside `gear`, `search` and `star-outline`: they are the ones
with the most interior detail (a hole, a handle, a ten-point outline), so they
show whether a new drawing carries the same weight and air.
