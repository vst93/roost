package app

import (
	"fmt"
	"runtime"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
)

func (a *App) shortcutFields(s store.Settings) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(Space24)).Children(func() {
		ui.Column().Style(style.Gap(Space4)).Children(func() {
			a.preferenceChoice("shortcuts-primary-modifier", S("shortcuts.primaryModifier"), primaryModifierIndex(s.PrimaryModifier, runtime.GOOS), primaryModifierOptionLabels(), func(i int) {
				choice := []string{primaryCtrl, primarySuper, primaryAlt}[i]
				if choice == defaultPrimaryName(runtime.GOOS) {
					choice = ""
				}
				a.setSettings(func(st *store.Settings) {
					st.PrimaryModifier = choice
					pruneShortcutConflicts(st)
				})
			})
			ui.Text(S("shortcuts.primaryModifierHint")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Padding(0, Space12), style.LineHeight(1.4))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Center)).Children(func() {
			ui.Text(S("shortcuts.intro")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1), style.MinWidth(0), style.LineHeight(1.4))
			a.settingsButton(S("shortcuts.resetAll")).Style(style.NoShrink(true)).Disabled(func() bool {
				a.rev.Get()
				return !shortcutCustomized(a.settings.Get(), runtime.GOOS)
			}).OnClick(a.resetAllShortcuts)
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			st := a.settings.Get()
			return fmt.Sprintf("%s:%d", resolvePrimaryName(st.PrimaryModifier, runtime.GOOS), a.shortcutsGen)
		}, func(_ string) {
			for _, group := range shortcutActionGroups {
				ui.Column().Style(style.Width(style.Fill), style.Gap(Space8)).Children(func() {
					a.preferenceSectionHeading(S("help." + group))
					ui.Column().Dividers(style.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
						for _, def := range shortcutActionList {
							if def.group != group {
								continue
							}
							def := def
							a.shortcutPreferenceRow(def)
						}
					})
				})
			}
		})
	})
}

func (a *App) shortcutPreferenceRow(def shortcutActionDef) {
	label := shortcutActionLabel(def)
	sig := ui.NewSignal(a.shortcutChord(def.id))
	rec := ui.ShortcutRecorder(sig).Label(label).Placeholder(S("shortcuts.record"))
	rec.Validate(func(chord ui.KeyShortcut) error {
		if other := a.shortcutConflict(def.id, chord); other != "" {
			return fmt.Errorf(S("shortcuts.conflict"), other)
		}
		return nil
	})
	rec.OnChange(func() {
		a.setShortcutOverride(def.id, sig.Peek())
	})
	labelContent := func() {
		ui.Text(label).Style(style.FontSize(13), style.TextColor(a.pal.Text))
		if hint := shortcutActionHint(def); hint != "" {
			ui.Text(hint).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.LineHeight(1.4))
		}
	}
	controls := func() {
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			rec.Element = rec.Element.Style(style.NoShrink(false), style.MinWidth(120), style.Width(170))
			ui.Show(func() bool {
				a.rev.Get()
				return shortcutHasOverride(a.settings.Get(), def.id)
			}, func() {
				a.settingsButton(S("shortcuts.reset")).Style(style.FontSize(12), style.NoShrink(true), style.MinHeight(0), style.Padding(Space4, Space8)).OnClick(func() {
					a.resetShortcut(def.id)
					sig.Set(a.shortcutChord(def.id))
				})
			})
		})
	}
	w, _ := windowSize()
	narrow := a.phone() || w < 600
	if narrow {
		ui.Column().Style(style.Gap(Space8), style.Padding(Space12, 0)).Children(func() {
			ui.Column().Style(style.Gap(Space4), style.MinWidth(0)).Children(labelContent)
			controls()
		})
		return
	}
	ui.Row().Style(style.Gap(Space16), style.Align(style.Center), style.Padding(Space12, 0)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4)).Children(labelContent)
		controls()
	})
}

func (a *App) shortcutConflict(forID string, chord ui.KeyShortcut) string {
	s := a.shortcutSettings()
	for _, def := range shortcutActionList {
		if def.id == forID {
			continue
		}
		if effectiveShortcutFor(s, runtime.GOOS, def.id) == chord {
			return shortcutActionLabel(def)
		}
	}
	return ""
}

func (a *App) setShortcutOverride(id string, chord ui.KeyShortcut) {
	def, ok := shortcutDefByID(id)
	if !ok {
		return
	}
	a.setSettings(func(s *store.Settings) {
		primary := resolvePrimaryModifier(s.PrimaryModifier, runtime.GOOS)
		defaultChord := def.def(runtime.GOOS, primary)
		if chord == defaultChord {
			delete(s.Shortcuts, id)
			return
		}
		if s.Shortcuts == nil {
			s.Shortcuts = map[string]string{}
		}
		if chord.IsZero() {
			s.Shortcuts[id] = ""
		} else {
			s.Shortcuts[id] = chord.Accelerator()
		}
	})
}

func (a *App) resetShortcut(id string) {
	a.setSettings(func(s *store.Settings) {
		delete(s.Shortcuts, id)
	})
}

func (a *App) resetAllShortcuts() {
	a.shortcutsGen++
	a.setSettings(func(s *store.Settings) {
		s.PrimaryModifier = ""
		s.Shortcuts = nil
	})
}

// pruneShortcutConflicts drops an explicit override that would collide with
// an action whose default moved onto the same chord when the primary modifier
// changed. The default action wins and the explicit action returns to its
// default chord.
func pruneShortcutConflicts(s *store.Settings) {
	for id := range s.Shortcuts {
		chord := effectiveShortcutFor(*s, runtime.GOOS, id)
		if chord.IsZero() {
			continue
		}
		for _, other := range shortcutActionList {
			if other.id == id {
				continue
			}
			if _, explicit := s.Shortcuts[other.id]; explicit {
				continue
			}
			if effectiveShortcutFor(*s, runtime.GOOS, other.id) == chord {
				delete(s.Shortcuts, id)
				break
			}
		}
	}
}
