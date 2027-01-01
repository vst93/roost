package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// multiSelectOption is one glass chip in a multiSelectRow. Its state lives in
// the caller's closures; the control only reads selected and disabled and
// reports toggles back through onToggle.
type multiSelectOption struct {
	key      string
	label    string
	glyph    string
	tooltip  string
	selected func() bool
	disabled func() bool
}

// multiSelectRow is one wrapped row of a multi-select control.
type multiSelectRow struct {
	key     string
	options []multiSelectOption
}

// multiSelectControl renders rows of glass chips. An unselected chip is clear
// glass with a rim, a selected one is a solid accent capsule with a leading
// check mark, hover is a wash and a press scales it down. Every chip is
// focusable and toggles with Space or Enter; a disabled chip dims, keeps its
// tooltip and ignores input.
// multiSelectGlass is the chip material: a solid accent capsule when
// selected, otherwise clear control glass with a glass rim around its edge.
func (a *App) multiSelectGlass(selected bool) chromeGlass {
	if selected {
		return chromeGlass{tint: a.pal.AccentFill, rim: a.pal.OnAccent.Alpha(.18), refract: true}
	}
	surface := a.pal.controlGlass()
	surface.rim = a.pal.glassRim()
	return surface
}

func (a *App) multiSelectControl(rows []multiSelectRow, onToggle func(row, option int) bool) {
	for ri, row := range rows {
		row, ri := row, ri
		ui.Row().Key("multi-select-"+row.key).Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
			for oi := range row.options {
				option, oi := row.options[oi], oi
				isSelected := func() bool {
					return option.selected != nil && option.selected()
				}
				isDisabled := func() bool {
					return option.disabled != nil && option.disabled()
				}
				activate := func() {
					if isDisabled() {
						return
					}
					if onToggle != nil && onToggle(ri, oi) {
						a.refresh()
					}
				}
				el := ui.Box().Key("multi-select-" + row.key + "-" + option.key).
					Role(ui.RoleCheckBox).Label(option.label).Checked(isSelected).
					Focusable().FocusRing(true).Disabled(isDisabled)
				if option.tooltip != "" {
					el = withTip(el, option.tooltip)
				}
				el = el.Style(
					style.MinHeight(a.actionSize()), style.Padding(0, Space12), style.Gap(Space4),
					style.Direction(style.Horizontal), style.Align(style.Center),
					style.Radius(RadiusPill),
					style.Hover(style.Background(a.pal.hoverWash())),
					style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.96)),
					style.Dynamic(func() style.Attr {
						if isDisabled() {
							return style.Of(style.Opacity(.45))
						}
						return style.Of()
					}),
					ui.Animate(colourTransition()),
				).MaterialFunc(func() ui.Material {
					return a.multiSelectGlass(isSelected())
				})
				el.OnClick(activate)
				el.OnKey(func(k ui.KeyEvent) bool {
					if isDisabled() {
						return false
					}
					if k.Key == ui.KeySpace || k.Key == ui.KeyEnter {
						activate()
						return true
					}
					return false
				})
				el.Children(func() {
					ui.Text(func() string {
						if isSelected() {
							return "✓"
						}
						return ""
					}).Style(style.Width(12), style.TextColor(a.pal.OnAccent), style.NoShrink(true)).AccessHidden(true)
					if option.glyph != "" {
						ui.Icon(icon(option.glyph)).Style(style.Width(Space16), style.Height(Space16), style.TextColor(func() style.Color {
							if isSelected() {
								return a.pal.OnAccent
							}
							return a.pal.Text2
						}))
					}
					ui.Text(option.label).Style(style.FontSize(12), style.TextColor(func() style.Color {
						if isDisabled() {
							return a.pal.Text3
						}
						if isSelected() {
							return a.pal.OnAccent
						}
						return a.pal.Text
					}), style.MaxLines(1), style.SingleLine(true))
				})
			}
		})
	}
}
