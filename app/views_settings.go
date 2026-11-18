package main

// The settings panel (M3-H6 §1–§2) and the main area's connect guidance (§3).
//
// The panel is an Asuka sheet — the platform's own modal: an AdwDialog on Linux,
// a sheet window on a Mac, a modal <dialog> in a browser (docs/navigation.md
// §Sheets). It is chosen over a popover because it is a form, not a bubble
// pointing at something, and over an inline panel because the endpoint a window
// reads from is not a detail of one pane: it is the window's.
//
// Two sections, in the order a person meets them:
//
//	Hermes   the service the desktop reads directly (desktop builds only)
//	Hub      the roostd hub both builds can read
//
// Each has its own Test connection and Save, because each is a separate
// connection with its own failure: a hub can be up while the Hermes behind it is
// down, and a Save of one must not be a Save of the other.
//
// The words are the spec's (main.go's constants); nothing here spells out a
// color, a radius or a size — those are tokens in theme.go.

import (
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"
)

// The two URL fields' placeholders: the address each service listens on by
// default, shown as an example rather than as a value (the label beside it says
// what the field is for). The token fields have none — a label is enough, and a
// hint in a password field reads as a password.
const (
	hermesExampleURL = "http://127.0.0.1:9119"
	hubExampleURL    = "http://127.0.0.1:7799"
)

// settingsSheet is the sheet node. It takes no space where it is declared.
func settingsSheet(s *state) ui.Node {
	return ui.Sheet(ui.SheetProps{
		Open: s.settingsOpen,
		// Large: a form of two sections does not fit half a window, and a sheet
		// the reader has to drag open every time is a worse one.
		Detents: ui.DetentLarge,
		Content: func() ui.Node { return settingsPanel(s) },
	})
}

// settingsPanel is the sheet's content: its title row, a hairline, and the
// sections (scrolling if the window is short).
func settingsPanel(s *state) ui.Node {
	// M155-U2: the sheet's body is an L1 pane with its own edges — the panel
	// step at glassPane's alpha, the contract's radius, a 1px rim.
	//
	// The window's own fill is drawn under it, because a glass layer is
	// translucent: the sheet is a dialog on its own surface, and a translucent
	// fill with nothing behind it composites to black (the whole panel went dark
	// the first time, M155-U2 §3).
	pane := paneGlass(theme.Panel, glassPane.Radius)
	return ui.View(ui.ViewProps{Style: ui.Style{Grow: 1, Background: theme.Bg}},
		ui.View(ui.ViewProps{Style: ui.Style{
			Grow:         1,
			Background:   pane.Background,
			Gradient:     pane.Gradient,
			Material:     pane.Material,
			CornerRadius: pane.CornerRadius,
			BorderWidth:  pane.BorderWidth,
			BorderColor:  pane.BorderColor,
		}},
			ui.Column(ui.Style{Grow: 1, Padding: ui.Symmetric(space4, space5), Gap: space3},
				ui.Row(ui.Style{Align: ui.AlignCenter, Gap: space2},
					ui.Text(ui.Val(settingsLabel),
						ui.Style{Font: fontHeader, Color: theme.Text, Lines: 1, Grow: 1}),
					ghostButtonTouch(ui.Val(doneLabel), func() { s.closeSettings() }, nil),
				),
				hairline(),
				ui.Scroll(ui.ScrollProps{Style: ui.Style{Grow: 1}},
					ui.Column(ui.Style{Gap: space5, Padding: ui.Edges{Top: space2}},
						themeSection(s),
						ui.Show(ui.Val(s.showHermes), func() ui.Node { return hermesSection(s) }),
						hubSection(s),
					),
				),
			),
		),
	)
}

// themeSection is the appearance picker (M154-U1): black / white / gray, with
// one line under it saying what a choice does. The explanation is inline in the
// section — the contract forbids floating hints, and a tooltip on a segment is
// unreadable on a touch screen anyway.
//
// The picker writes s.themeSel; the root view derives the palette from it (so
// one render swaps the whole window) and the state's effect saves the choice
// next to the endpoints in roost's settings file.
func themeSection(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Label: ui.Val(appearanceSectionName),
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		ui.Text(ui.Val(appearanceLabel), ui.Style{Font: fontTitle, Color: theme.Text, Lines: 1}),
		// Not ui.Segmented: the platform's control draws its labels in GTK's
		// color, which on this panel is near-black on near-black (M155-U2 §3).
		// app/segmented.go is the same control from this design's tokens.
		segmented(themeSegments, s.themeSel, func(i int) { s.themeSel.Set(i) }),
		ui.Text(ui.Val(s.appearanceNote()), ui.Style{Font: fontNotice, Color: theme.Text2}),
	)
}

// appearanceNote is the one line under the picker: what a choice does, and where
// it is kept. The desktop keeps it in roost's settings file; the web build has no
// disk (settingsPath is ""), so it says what is true there.
func (s *state) appearanceNote() string {
	if s.settingsPath == "" {
		return appearanceNoteWeb
	}
	return appearanceNote
}

// hermesSection is the desktop's direct connection: the URL, the authentication
// mechanism and its credential, Test connection and Save.
//
// The picker exists because a Hermes instance has two ways in and the fields that
// carry them are different secrets (M51-H23): a deployment session token, or the
// `dashboard.basic_auth` account. Showing both at once would invite typing a
// password into a token field, so the panel shows the one that was chosen and
// keeps the other's value in the settings file.
func hermesSection(s *state) ui.Node {
	// Get, not Peek: the picker writes the signal, and this has to re-render
	// when it does (Peek would freeze the fields on whatever was there first).
	account := signal.Func(func() bool { return s.hermesAuth.Get() == 1 })
	return ui.View(ui.ViewProps{
		Label: ui.Val(hermesSectionName),
		Keys:  ui.KeyMap{ui.Cmd("enter"): func() { s.saveHermes() }},
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		ui.Text(ui.Val(hermesLabel), ui.Style{Font: fontTitle, Color: theme.Text, Lines: 1}),
		fieldRow(hermesURLLabel, ui.TextField(ui.TextFieldProps{
			Value:          s.hermesURL,
			Placeholder:    ui.Val(hermesExampleURL),
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHermes() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		fieldRow(hermesAuthLabel, segmented(
			[]string{authModeTokenSegment, authModePasswordSegment}, s.hermesAuth,
			func(i int) { s.hermesAuth.Set(i) })),
		// Token mode: the deployment secret.
		ui.Show(signal.Func(func() bool { return !account.Get() }), func() ui.Node {
			return fieldRow(hermesTokenLabel, ui.TextField(ui.TextFieldProps{
				Value:          s.hermesToken,
				Placeholder:    ui.Val(""),
				Secure:         true, // never shown in clear: a token is a password
				Autocorrect:    ui.AutocorrectNo,
				Autocapitalize: ui.CapitalizeNone,
				OnSubmit:       func() { s.saveHermes() },
				Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
			}))
		}),
		// Account mode: the two `dashboard.basic_auth` fields.
		ui.Show(account, func() ui.Node {
			return ui.Column(ui.Style{Gap: space2, Align: ui.AlignStretch},
				fieldRow(hermesUserLabel, ui.TextField(ui.TextFieldProps{
					Value:          s.hermesUser,
					Placeholder:    ui.Val(""),
					Autocorrect:    ui.AutocorrectNo,
					Autocapitalize: ui.CapitalizeNone,
					OnSubmit:       func() { s.saveHermes() },
					Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
				})),
				fieldRow(hermesPassLabel, ui.TextField(ui.TextFieldProps{
					Value:          s.hermesPass,
					Placeholder:    ui.Val(""),
					Secure:         true,
					Autocorrect:    ui.AutocorrectNo,
					Autocapitalize: ui.CapitalizeNone,
					OnSubmit:       func() { s.saveHermes() },
					Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
				})),
			)
		}),
		// M51-H23: which mechanism to pick, and where each value comes from. The
		// sentence is the part a person cannot guess from two fields.
		ui.Text(ui.Val(hermesAuthNote), ui.Style{Font: fontNotice, Color: theme.Text2}),
		sectionActions(func() { s.testHermes() }, func() { s.saveHermes() }),
		probeLine(s.hermesProbe),
	)
}

// hubSection is the hub: the same two fields, the same two actions.
func hubSection(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Label: ui.Val(hubSectionName),
		Keys:  ui.KeyMap{ui.Cmd("enter"): func() { s.saveHub() }},
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		ui.Text(ui.Val(hubLabel), ui.Style{Font: fontTitle, Color: theme.Text, Lines: 1}),
		fieldRow(hubURLLabel, ui.TextField(ui.TextFieldProps{
			Value:          s.hubURL,
			Placeholder:    ui.Val(hubExampleURL),
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHub() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		fieldRow(hubTokenLabel, ui.TextField(ui.TextFieldProps{
			Value:          s.hubToken,
			Placeholder:    ui.Val(""),
			Secure:         true,
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHub() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		sectionActions(func() { s.testHub() }, func() { s.saveHub() }),
		probeLine(s.hubProbe),
	)
}

// fieldRow is one labelled field: the label at a fixed width, the field filling
// the rest, so the two sections' fields line up.
func fieldRow(label string, field ui.Node) ui.Node {
	return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ui.Text(ui.Val(label), ui.Style{
			Font: fontUI, Color: theme.Text2, Lines: 1, Width: ui.Pt(formLabelWidth),
		}),
		field,
	)
}

// sectionActions is Test connection and Save: the quiet button and the other
// quiet button. Neither is the window's primary action — the panel is a form,
// and the one filled control in this design stays the send circle.
func sectionActions(test, save func()) ui.Node {
	return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ghostButtonTouch(ui.Val(testLabel), test, nil),
		ghostButtonTouch(ui.Val(saveLabel), save, nil),
	)
}

// probeLine is one Test connection's outcome: the "ok · …" line in the secondary
// color, or the reason in the blocked color with the command that fixes it under
// it, copyable.
func probeLine(p *signal.Signal[probeResult]) ui.Node {
	return ui.Show(signal.Func(func() bool { return p.Get().Text != "" }), func() ui.Node {
		return ui.Column(ui.Style{Gap: space2, Align: ui.AlignStretch},
			ui.Text(signal.Func(func() string { return p.Get().Text }), ui.StyleFunc(func() ui.Style {
				if p.Get().OK {
					return ui.Style{Font: fontNotice, Color: theme.Text2}
				}
				return ui.Style{Font: fontNotice, Color: theme.Blocked}
			})),
			ui.Show(signal.Func(func() bool { return p.Get().Command != "" }), func() ui.Node {
				return commandBlock(signal.Func(func() string { return p.Get().Command }))
			}),
		)
	})
}

// commandBlock is a copyable one-liner: the elevated step, radius 12, the
// monospaced face at 12.5, and Copy in its top right corner (DESIGN §4). It is
// the same block an unfolded tool line draws, for the same reason: a command is
// something to copy, not to read aloud.
func commandBlock(cmd signal.Accessor[string]) ui.Node {
	card := cardGlass(theme.Elevated, radiusCode)
	return ui.View(ui.ViewProps{Style: ui.Style{
		Background:   card.Background,
		Gradient:     card.Gradient,
		Material:     card.Material,
		CornerRadius: card.CornerRadius,
		BorderWidth:  card.BorderWidth,
		BorderColor:  card.BorderColor,
		Padding:      ui.All(space3),
		Gap:          space2,
	}},
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ui.Text(cmd, ui.Style{Font: fontMono, Color: theme.Text2, Lines: 1, Grow: 1}),
			ghostButtonTouch(ui.Val(copyLabel), func() { ui.Copy(cmd.Get()) }, nil),
		),
	)
}

// tokenHintBlock is M18-H9's third way out of a rejected hub token: the file
// `roostd serve` keeps its token in, when this build can read it.
//
// Two shapes, never both:
//
//	the file holds a different token  a button that adopts it, captioned with the
//	                                  path it is about to read, so the press is an
//	                                  informed one
//	the file holds the refused token   one sentence saying so — no button, because
//	                                  adopting it again would be the same 401
//
// On the web neither appears: hubtoken_js.go finds no file, and a button that
// cannot work is worse than the sentence that already names the path.
func tokenHintBlock(s *state) ui.Node {
	hint := signal.Func(func() hubTokenHint { return s.tokenHint.Get() })
	caption := signal.Func(func() string { return hubTokenCaptionPre + hint.Get().Path })
	return ui.Column(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ui.Show(signal.Func(func() bool { return hint.Get().adoptable() }), func() ui.Node {
			return ui.Column(ui.Style{Gap: space2, Align: ui.AlignCenter},
				ghostButtonTouch(ui.Val(useHubTokenLabel), func() { s.adoptHubToken() }, nil),
				ui.Text(caption, ui.Style{Font: fontNotice, Color: theme.Text3, TextAlign: ui.TextCenter, Lines: 1}),
			)
		}),
		ui.Show(signal.Func(func() bool { return hint.Get().stale() }), func() ui.Node {
			return ui.Text(ui.Val(hubTokenSameNote), ui.Style{Font: fontNotice, Color: theme.Text2, TextAlign: ui.TextCenter})
		}),
	)
}

// connectPane is the main area when the channel is unavailable (M3-H6 §3): the
// title, the one line that says why roost cannot read the agent's files instead,
// the command that starts the service, and the two ways out. No list, no count,
// no "0 sessions": roost does not know what is in there, and says so.
//
// An unauthorized answer gets one more sentence under the first (guide.Note):
// the address is right and the token is not, which is a different fix — retype
// the token in Settings, not start another service.
func connectPane(s *state) ui.Node {
	title := signal.Func(func() string { return s.guide.Get().Title })
	line := signal.Func(func() string { return s.guide.Get().Line })
	note := signal.Func(func() string { return s.guide.Get().Note })
	cmd := signal.Func(func() string { return s.guide.Get().Command })
	return ui.View(ui.ViewProps{Style: ui.Style{
		Grow:     1,
		Align:    ui.AlignCenter,
		Justify:  ui.JustifyCenter,
		Padding:  ui.All(space6),
		MinWidth: ui.Pt(0),
	}},
		ui.Column(ui.Style{Gap: space3, Align: ui.AlignCenter, MaxWidth: ui.Pt(connectMaxWidth)},
			ui.Text(title, ui.Style{Font: fontDisplay, Color: theme.Text, TextAlign: ui.TextCenter}),
			ui.Text(line, ui.Style{Font: fontNotice, Color: theme.Text2, TextAlign: ui.TextCenter}),
			ui.Show(signal.Func(func() bool { return note.Get() != "" }), func() ui.Node {
				return ui.Text(note, ui.Style{Font: fontNotice, Color: theme.Text2, TextAlign: ui.TextCenter})
			}),
			tokenHintBlock(s),
			commandBlock(cmd),
			ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
				ghostButtonTouch(ui.Val(openSettingsLabel), func() { s.openSettings() }, nil),
				ghostButtonTouch(ui.Val(retryLabel), func() { s.retry() }, nil),
			),
		),
	)
}

// repairPane is the main area when the channel answered "the thing behind me is
// not running" (M148-F6): the hub's own sentence, the command that starts what
// it could not reach in a block with a Copy button, and the two ways on — fix it
// on the machine that runs the agent, or point roost somewhere else.
//
// It is not the connect guidance. The address is right, the token was accepted,
// and the hub is up and talking: "Connect to a hub" over this answer would name
// a problem the reader does not have. Retry is here because the usual next move
// is running that command in another window and pressing it.
func repairPane(s *state) ui.Node {
	text := signal.Func(func() string { return s.repair.Get().Text })
	cmd := signal.Func(func() string { return s.repair.Get().Command })
	return ui.View(ui.ViewProps{Style: ui.Style{
		Grow:     1,
		Align:    ui.AlignCenter,
		Justify:  ui.JustifyCenter,
		Padding:  ui.All(space6),
		MinWidth: ui.Pt(0),
	}},
		ui.Column(ui.Style{Gap: space3, Align: ui.AlignCenter, MaxWidth: ui.Pt(connectMaxWidth)},
			ui.Text(ui.Val(repairTitle), ui.Style{Font: fontDisplay, Color: theme.Text, TextAlign: ui.TextCenter}),
			ui.Text(text, ui.Style{Font: fontNotice, Color: theme.Text2, TextAlign: ui.TextCenter}),
			// No command means the hub offered prose only (an older hub, or a
			// failure whose cause is not a line to paste): the sentence above is
			// then the whole answer, and a block with nothing in it would be a
			// Copy button that copies "".
			ui.Show(signal.Func(func() bool { return cmd.Get() != "" }), func() ui.Node {
				return commandBlock(cmd)
			}),
			// A hub too old to send the bare command still sent its prose fix, and
			// dropping it would leave the sentence above with nothing to do about
			// it. Shown only when there is no block, so the fix appears once.
			ui.Show(signal.Func(func() bool {
				hint := s.repair.Get().Hint
				command := s.repair.Get().Command
				return command == "" && hint != ""
			}), func() ui.Node {
				return ui.Text(signal.Func(func() string { return s.repair.Get().Hint }),
					ui.Style{Font: fontNotice, Color: theme.Text2, TextAlign: ui.TextCenter})
			}),
			ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
				ghostButtonTouch(ui.Val(retryLabel), func() { s.retry() }, nil),
				ghostButtonTouch(ui.Val(openSettingsLabel), func() { s.openSettings() }, nil),
			),
		),
	)
}
