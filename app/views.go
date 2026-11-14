package main

import (
	"time"

	"github.com/egoist/asuka/colors"
	"github.com/egoist/asuka/fonts"
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// sessionsPane is the left column: Refresh and New session, the count, and the
// session list.
func sessionsPane(s *state) ui.Node {
	return ui.Column(ui.Style{Width: ui.Pt(340), Gap: 8, Padding: ui.Symmetric(10, 12)},
		ui.Row(ui.Style{Gap: 8, Align: ui.AlignCenter},
			ui.Button(ui.ButtonProps{Title: ui.Val(refreshLabel), OnPress: func() { s.loadSessions() }}),
			ui.Button(ui.ButtonProps{
				Title:    ui.Val(newLabel),
				OnPress:  func() { s.newSession() },
				Disabled: s.sending,
			}),
		),
		ui.Text(signal.Func(func() string { return rui.CountLabel(len(s.sessions.Get())) }),
			ui.Style{Font: fonts.Caption, Color: colors.SecondaryLabel, Lines: 1}),
		ui.Show(s.loading, func() ui.Node {
			return ui.Text(ui.Val("Loading…"), ui.Style{Font: fonts.Caption, Color: colors.SecondaryLabel})
		}),
		ui.Show(signal.Func(func() bool { return s.listErr.Get() != "" }), func() ui.Node {
			return ui.Text(s.listErr, ui.Style{Font: fonts.Caption, Color: colors.Red, Lines: 4})
		}),
		ui.List(ui.ListProps{
			Appearance: ui.ListBare,
			Style:      ui.Style{Grow: 1},
		}, s.sessions, func(sess proto.Session) string { return sess.ID }, sessionRow(s)),
	)
}

// sessionRow is one list row: title, then "source · relative time · status".
func sessionRow(s *state) func(item signal.Accessor[proto.Session], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[proto.Session], _ signal.Accessor[int]) ui.Node {
		return ui.View(ui.ViewProps{
			OnPress: func() { s.selectSession(item.Get().ID) },
			Style: ui.StyleFunc(func() ui.Style {
				style := ui.Style{Padding: ui.Symmetric(8, 10), Gap: 2, CornerRadius: 8}
				if s.selected.Get() == item.Get().ID {
					style.Background = colors.SecondaryBackground
				}
				return style
			}),
		},
			ui.Text(signal.Func(func() string { return rui.SessionTitle(item.Get()) }),
				ui.Style{Font: fonts.Headline, Lines: 1}),
			ui.Text(signal.Func(func() string { return rui.SessionSubtitle(item.Get(), time.Now()) }),
				ui.StyleFunc(func() ui.Style {
					return ui.Style{Font: fonts.Caption, Color: toneColor(rui.StatusTone(item.Get().Status)), Lines: 1}
				})),
		)
	}
}

// hubBar is the top strip: on the web, a Hub button at the right that opens the
// settings panel (Hub URL, Token, Save); on the desktop, nothing at all (its
// hub comes from ROOST_HUB, and an empty view costs no height).
func hubBar(s *state) ui.Node {
	if !s.hubPanel {
		return ui.View(ui.ViewProps{Style: ui.Style{Height: ui.Pt(0)}})
	}
	return ui.Column(ui.Style{Padding: ui.Symmetric(6, 12), Gap: 6},
		ui.Row(ui.Style{Gap: 8, Align: ui.AlignCenter, Justify: ui.JustifyEnd},
			ui.Button(ui.ButtonProps{Title: ui.Val(hubLabel), OnPress: func() { s.toggleHub() }}),
		),
		ui.Show(s.hubOpen, func() ui.Node { return hubPanel(s) }),
	)
}

// hubPanel is the hub settings: where the hub is, the token that unlocks it, and
// Save. Saving stores both (localStorage on the web) and reconnects at once, so
// the session list under it is the new hub's.
func hubPanel(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Keys: ui.KeyMap{ui.Cmd("enter"): func() { s.saveHub() }},
		Style: ui.Style{
			Padding:      ui.Symmetric(10, 12),
			Gap:          6,
			Background:   colors.SecondaryBackground,
			CornerRadius: 8,
		},
	},
		ui.TextField(ui.TextFieldProps{
			Value:          s.hubURL,
			Placeholder:    ui.Val(hubURLLabel),
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			Style:          ui.Style{Lines: 1},
		}),
		ui.TextField(ui.TextFieldProps{
			Value:          s.hubToken,
			Placeholder:    ui.Val(hubTokenLabel),
			Secure:         true,
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHub() },
			Style:          ui.Style{Lines: 1},
		}),
		ui.Row(ui.Style{Gap: 8, Align: ui.AlignCenter},
			ui.Button(ui.ButtonProps{Title: ui.Val(saveLabel), OnPress: func() { s.saveHub() }}),
			ui.Show(signal.Func(func() bool { return s.hubErr.Get() != "" }), func() ui.Node {
				return ui.Text(s.hubErr, ui.Style{Font: fonts.Caption, Color: colors.Red, Lines: 2})
			}),
		),
	)
}

// divider is the hairline between the panes.
func divider() ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{Width: ui.Pt(1), Background: colors.Separator}})
}

// transcriptPane is the right column: the empty state, the transcript, and the
// composer under both.
func transcriptPane(s *state) ui.Node {
	hasTarget := signal.Func(func() bool { return s.canCompose() })
	return ui.Column(ui.Style{Grow: 1},
		// The web build with no hub yet: say what to do, not nothing. This is the
		// state M3-H1 could only report as an error (docs/M3-H1.md §3.1).
		ui.Show(signal.Func(func() bool { return !s.connected.Get() }), func() ui.Node {
			return ui.View(ui.ViewProps{Style: ui.Style{Grow: 1, Justify: ui.JustifyCenter, Align: ui.AlignCenter}},
				ui.Text(ui.Val(hubNeededText), ui.Style{Font: fonts.Body, Color: colors.SecondaryLabel}))
		}),
		ui.Show(signal.Func(func() bool { return s.connected.Get() && !s.canCompose() }), func() ui.Node {
			return ui.View(ui.ViewProps{Style: ui.Style{Grow: 1, Justify: ui.JustifyCenter, Align: ui.AlignCenter}},
				ui.Text(ui.Val(pickText), ui.Style{Font: fonts.Body, Color: colors.SecondaryLabel}))
		}),
		ui.Show(hasTarget, func() ui.Node {
			// The list node is kept so a turn's answer can scroll into view.
			s.trList = ui.List(ui.ListProps{
				Appearance: ui.ListBare,
				Style:      ui.Style{Grow: 1},
				// AnchorBottom: a chat's list. It opens at its last row and stays
				// there as rows are added, so an answer that arrives scrolls into
				// view by itself.
				Anchor: ui.AnchorBottom,
			}, s.rows, func(r row) int { return r.Idx }, transcriptRow(s))
			return ui.Column(ui.Style{Grow: 1, Padding: ui.Symmetric(10, 14), Gap: 6},
				ui.Text(signal.Func(func() string { return s.selectedTitle() }),
					ui.Style{Font: fonts.Headline, Lines: 1}),
				ui.Show(s.trLoading, func() ui.Node {
					return ui.Text(ui.Val("Loading…"), ui.Style{Font: fonts.Caption, Color: colors.SecondaryLabel})
				}),
				ui.Show(signal.Func(func() bool { return s.trErr.Get() != "" }), func() ui.Node {
					return ui.Text(s.trErr, ui.Style{Font: fonts.Caption, Color: colors.Red, Lines: 4})
				}),
				s.trList,
			)
		}),
		composer(s),
	)
}

// composer is the input under the transcript: the turn's error (or the notice
// that it was cancelled), a multi-line field, Send and Cancel, and Sending…
// while a turn runs. Cmd/Ctrl+Enter sends too (the KeyMap sits on the composer,
// so the key reaches it from the field inside).
func composer(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Keys: ui.KeyMap{ui.Cmd("enter"): func() { s.send() }},
		Style: ui.Style{
			Padding:     ui.Symmetric(8, 14),
			Gap:         6,
			BorderWidth: 1,
			BorderColor: colors.Separator,
			Align:       ui.AlignStretch,
		},
	},
		ui.Show(signal.Func(func() bool { return s.sendErr.Get() != "" }), func() ui.Node {
			return ui.Text(s.sendErr, ui.Style{Font: fonts.Caption, Color: colors.Red, Lines: 4})
		}),
		ui.TextField(ui.TextFieldProps{
			Value:       s.draft,
			Placeholder: ui.Val(placeholder),
			Multiline:   true,
			ReturnKey:   ui.ReturnSend,
			Disabled:    s.composerDisabled(),
			Style:       ui.Style{Lines: 4, MinHeight: ui.Pt(56)},
		}),
		ui.Row(ui.Style{Gap: 8, Align: ui.AlignCenter},
			ui.Button(ui.ButtonProps{
				Title:    ui.Val(sendLabel),
				OnPress:  func() { s.send() },
				Disabled: s.sendDisabled(),
			}),
			ui.Button(ui.ButtonProps{
				Title:    ui.Val(cancelLabel),
				OnPress:  func() { s.cancelSend() },
				Disabled: s.cancelDisabled(),
			}),
			ui.Show(s.sending, func() ui.Node {
				return ui.Text(ui.Val(sendingLabel),
					ui.Style{Font: fonts.Caption, Color: colors.SecondaryLabel, Lines: 1})
			}),
		),
	)
}

// composerDisabled is the field's state: no target (nothing selected and no new
// session being composed), or a turn in flight. A sending turn keeps the text
// visible but not editable, so the user can still copy it.
func (s *state) composerDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool { return s.sending.Get() || !s.canCompose() })
}

// sendDisabled gates Send: no target, or a turn already running.
func (s *state) sendDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool { return s.sending.Get() || !s.canCompose() })
}

// cancelDisabled gates Cancel: only a running turn can be cancelled.
func (s *state) cancelDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool { return !s.sending.Get() })
}

// transcriptRow renders one event: prose, or a tool line folded to one row.
func transcriptRow(s *state) func(item signal.Accessor[row], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[row], _ signal.Accessor[int]) ui.Node {
		ev := func() proto.Event { return item.Get().Ev }
		return ui.View(ui.ViewProps{Style: ui.Style{Padding: ui.Symmetric(6, 0), Gap: 2}},
			// "You" / "Assistant" / "thinking"; tool lines have no author line.
			ui.Show(signal.Func(func() bool { return rui.Author(ev()) != "" }), func() ui.Node {
				return ui.Text(signal.Func(func() string { return rui.Author(ev()) }),
					ui.Style{Font: fonts.Caption.Weighted(fonts.Semibold), Color: colors.SecondaryLabel})
			}),
			ui.Show(signal.Func(func() bool { return rui.Foldable(ev()) }),
				func() ui.Node { return toolRow(s, item) },
				func() ui.Node { return proseRow(item) }),
		)
	}
}

// toolRow is a tool call or result: one line ("▸ web_search") that opens to the
// first 500 characters of its text.
func toolRow(s *state, item signal.Accessor[row]) ui.Node {
	return ui.View(ui.ViewProps{
		OnPress: func() { s.toggle(item.Get().Idx) },
		Style:   ui.Style{Padding: ui.Symmetric(2, 0), Gap: 4},
	},
		ui.Text(signal.Func(func() string {
			return rui.FoldLabel(item.Get().Ev, s.open.Get()[item.Get().Idx])
		}), ui.Style{Font: fonts.Callout, Color: colors.Accent, Lines: 1}),
		ui.Show(signal.Func(func() bool { return s.open.Get()[item.Get().Idx] }), func() ui.Node {
			return ui.Text(signal.Func(func() string { return rui.EventText(item.Get().Ev) }),
				ui.Style{Font: fonts.Footnote, Color: colors.SecondaryLabel})
		}),
	)
}

// proseRow is a message's or a thinking block's text; thinking is de-emphasized.
func proseRow(item signal.Accessor[row]) ui.Node {
	return ui.Text(signal.Func(func() string { return item.Get().Ev.Text }), ui.StyleFunc(func() ui.Style {
		if rui.Muted(item.Get().Ev) {
			return ui.Style{Font: fonts.Callout, Color: colors.SecondaryLabel}
		}
		return ui.Style{Font: fonts.Body}
	}))
}

// selectedTitle is the transcript header: the selected session's title, or the
// new-session draft's.
func (s *state) selectedTitle() string {
	if s.newDraft.Get() {
		return newTitle
	}
	id := s.selected.Get()
	for _, sess := range s.sessions.Get() {
		if sess.ID == id {
			return rui.SessionTitle(sess)
		}
	}
	return id
}

// toneColor maps the toolkit-free Tone of internal/ui onto Asuka's semantic
// colors (which follow the platform's dark mode and accent).
func toneColor(t rui.Tone) ui.Color {
	switch t {
	case rui.TonePositive:
		return colors.Green
	case rui.ToneAccent:
		return colors.Accent
	case rui.ToneWarn:
		return colors.Orange
	default:
		return colors.SecondaryLabel
	}
}
