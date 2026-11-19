package main

// The settings panel (M3-H6 §1–§2, regrouped and explained in M157-U4) and the
// main area's connect guidance (§3).
//
// The panel is an Asuka sheet — the platform's own modal: an AdwDialog on Linux,
// a sheet window on a Mac, a modal <dialog> in a browser (docs/navigation.md
// §Sheets). It is chosen over a popover because it is a form, not a bubble
// pointing at something, and over an inline panel because the endpoint a window
// reads from is not a detail of one pane: it is the window's.
//
// U4's shape: three groups, each with an eyebrow, and every field carrying one
// line under it (settings_help.go) that says what it is for. Nothing floats: a
// line is a sibling Text in the same column, because the contract forbids
// popovers and tooltips for explanation (§5) and a touch screen cannot hover one
// anyway. Order is the order a person meets the questions:
//
//	Connection   the two endpoints (Hermes on the desktop, Hub on both)
//	Appearance   black / white / gray
//	About        where the settings live, and which channel is in use
//
// Each endpoint has its own Test connection and Save, because each is a separate
// connection with its own failure: a hub can be up while the Hermes behind it is
// down, and a Save of one must not be a Save of the other.
//
// The words are the spec's (main.go's and settings_help.go's constants); nothing
// here spells out a color, a radius or a size — those are tokens in theme.go.

import (
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/i18n"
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
		// Large: a form of three groups does not fit half a window, and a sheet
		// the reader has to drag open every time is a worse one.
		Detents: ui.DetentLarge,
		Content: func() ui.Node { return settingsPanel(s) },
	})
}

// settingsPanel is the sheet's content: its title row, a hairline, and the
// groups (scrolling if the window is short).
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
						// Appearance first, and deliberately: it is one row of
						// three segments, and the Connection group is a five-field
						// form whose explanation lines make it taller than the
						// sheet. With the form first, the theme picker was below
						// the fold on every window — a setting a person cannot see
						// without scrolling is one they will not find (M157-U4 §2,
						// caught by the U1 probe going red on the new layout).
						settingsGroupHeading(groupAppearance, themeSection(s)),
						settingsGroupHeading(groupLanguage, languageSection(s)),
						settingsGroup(groupConnection, connectionSections(s)...),
						settingsGroup(groupAbout, aboutSection(s)),
					),
				),
			),
		),
	)
}

// connectionSections is the Connection group's content: the Hermes section on a
// build that can reach a loopback service (the desktop), the Hub section on
// every build. The slice is built in one place so the group's shape and the
// sections inside it cannot disagree about which of them exists.
func connectionSections(s *state) []ui.Node {
	if s.showHermes {
		return []ui.Node{hermesSection(s), hubSection(s)}
	}
	return []ui.Node{hubSection(s)}
}

// settingsGroupHeading is settingsGroup for a group whose only child has no
// heading of its own: the eyebrow *is* the heading, in the title's face, so the
// word appears once and a person still knows what the control below it is.
func settingsGroupHeading(name string, sections ...ui.Node) ui.Node {
	children := make([]ui.Node, 0, len(sections)+1)
	children = append(children, ui.Text(ui.Val(name), ui.Style{
		Font: fontTitle, Color: theme.Text, Lines: 1,
	}))
	children = append(children, sections...)
	return ui.View(ui.ViewProps{
		Label: ui.Val(name + " group"),
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	}, children...)
}

// settingsGroup is one eyebrow and the sections under it. It is a plain View
// with a Label, so a screen reader (and a test) can name the group a field
// belongs to without the eyebrow being a second heading in the same words.
func settingsGroup(name string, sections ...ui.Node) ui.Node {
	children := make([]ui.Node, 0, len(sections)+1)
	// Text2, not Text3: an eyebrow is a heading a person reads, and Text3 is
	// this palette's *disabled* step (3:1, contract §2.2). The first version of
	// this line used Text3 and the group's own name was the hardest thing on the
	// panel to read — the real-window probe could not recognize "Connection"
	// until it was moved up a step (M157-U4 §2).
	children = append(children, ui.Text(ui.Val(name), ui.Style{
		Font: fontMeta, Color: theme.Text2, Lines: 1,
	}))
	children = append(children, sections...)
	return ui.View(ui.ViewProps{
		Label: ui.Val(name + " group"),
		Style: ui.Style{Gap: space3, Align: ui.AlignStretch},
	}, children...)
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
		// The group's heading above says "Appearance" already; a second one here
		// would be the same word twice on one screen.
		// Not ui.Segmented: the platform's control draws its labels in GTK's
		// color, which on this panel is near-black on near-black (M155-U2 §3).
		// app/segmented.go is the same control from this design's tokens.
		segmented(themeSegments(), s.themeSel, func(i int) { s.themeSel.Set(i) }),
		ui.Text(ui.Val(s.appearanceNote()), ui.Style{Font: fontNotice, Color: theme.Text2}),
	)
}

// languageSection is the language picker (M169-U5, contract §2.5): the two
// catalogs roost ships, with one line under it saying what a choice does. It is
// the same control as the theme picker (app/segmented.go), because it is the
// same kind of question — a window-level preference with two or three answers.
//
// The two words are each language's own name ("English", "简体中文"), not a
// translation of the other's: a person looking for their language finds it by
// reading it, and a window that has just switched to a language the reader does
// not know still shows a way back.
func languageSection(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Label: ui.Val(languageSectionName),
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		segmented(langSegments(), s.langSel, func(i int) { s.langSel.Set(i) }),
		ui.Text(ui.Val(s.languageNote()), ui.Style{Font: fontNotice, Color: theme.Text2}),
	)
}

// languageNote is the one line under the picker: what a choice does and where it
// is kept. The desktop writes roost's settings file; the browser has only its own
// storage (settingsPath is "").
func (s *state) languageNote() string {
	if s.settingsPath == "" {
		return languageNoteWeb
	}
	return languageNote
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
// mechanism and its credential, Test connection and Save. Every field has its
// explanation under it (settings_help.go), and the Save's outcome is a line
// above the buttons rather than a silent close.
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
		fieldRow(hermesURLLabel, helpHermesURL, ui.TextField(ui.TextFieldProps{
			Value:          s.hermesURL,
			Placeholder:    ui.Val(hermesExampleURL),
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHermes() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		fieldRow(hermesAuthLabel, hermesAuthNote, segmented(
			[]string{authModeTokenSegment, authModePasswordSegment}, s.hermesAuth,
			func(i int) { s.hermesAuth.Set(i) })),
		// Token mode: the deployment secret.
		ui.Show(signal.Func(func() bool { return !account.Get() }), func() ui.Node {
			return fieldRow(hermesTokenLabel, helpHermesToken, ui.TextField(ui.TextFieldProps{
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
				fieldRow(hermesUserLabel, helpHermesAccount, ui.TextField(ui.TextFieldProps{
					Value:          s.hermesUser,
					Placeholder:    ui.Val(""),
					Autocorrect:    ui.AutocorrectNo,
					Autocapitalize: ui.CapitalizeNone,
					OnSubmit:       func() { s.saveHermes() },
					Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
				})),
				fieldRow(hermesPassLabel, "", ui.TextField(ui.TextFieldProps{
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
		sectionActions(func() { s.testHermes() }, func() { s.saveHermes() }),
		savedLine(s.hermesSaved),
		probeLine(s.hermesProbe),
	)
}

// hubSection is the hub: the same two fields, the same two actions, the same
// one-line explanations.
func hubSection(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Label: ui.Val(hubSectionName),
		Keys:  ui.KeyMap{ui.Cmd("enter"): func() { s.saveHub() }},
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		ui.Text(ui.Val(hubLabel), ui.Style{Font: fontTitle, Color: theme.Text, Lines: 1}),
		fieldRow(hubURLLabel, helpHubURL, ui.TextField(ui.TextFieldProps{
			Value:          s.hubURL,
			Placeholder:    ui.Val(hubExampleURL),
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHub() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		fieldRow(hubTokenLabel, helpHubToken, ui.TextField(ui.TextFieldProps{
			Value:          s.hubToken,
			Placeholder:    ui.Val(""),
			Secure:         true,
			Autocorrect:    ui.AutocorrectNo,
			Autocapitalize: ui.CapitalizeNone,
			OnSubmit:       func() { s.saveHub() },
			Style:          ui.Style{Lines: 1, Font: fontUI, Color: theme.Text, Grow: 1},
		})),
		sectionActions(func() { s.testHub() }, func() { s.saveHub() }),
		savedLine(s.hubSaved),
		probeLine(s.hubProbe),
	)
}

// aboutSection is the third group: what roost does, where this build keeps its
// settings, and which channel the window is on right now. All three are facts
// the window already holds — the section exists so a person can read them
// without a terminal, which is what "a mature product's settings page" means in
// practice (contract §2.6).
func aboutSection(s *state) ui.Node {
	return ui.View(ui.ViewProps{
		Label: ui.Val(aboutSectionName),
		Style: ui.Style{Gap: space2, Align: ui.AlignStretch},
	},
		ui.Text(ui.Val(helpAboutIntro), ui.Style{Font: fontNotice, Color: theme.Text2}),
		aboutRow(aboutStoreLabel, signal.Func(func() string {
			if s.settingsPath == "" {
				return aboutWebStore
			}
			return s.settingsPath
		})),
		aboutRow(aboutChannelLabel, signal.Func(func() string {
			if label := s.channel.Get(); label != "" {
				return label
			}
			return noChannelText
		})),
	)
}

// aboutRow is one read-only fact: its name at the label column's width, its
// value filling the rest and selectable (a path is something to copy).
func aboutRow(label string, value signal.Accessor[string]) ui.Node {
	return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ui.Text(ui.Val(label), ui.Style{
			Font: fontUI, Color: theme.Text2, Lines: 1, Width: ui.Pt(formLabelWidth),
		}),
		ui.Text(value, ui.Style{Font: fontMono, Color: theme.Text, Lines: 2, Grow: 1}),
	)
}

// fieldRow is one labelled field and its explanation: the label at a fixed
// width, the field filling the rest, so the two sections' fields line up, and
// one line under both saying what the field is for.
//
// The explanation is inside this row's column, not an overlay: it pushes the
// next field down instead of covering it, and it is read by the same OCR and the
// same screen reader that read the label (contract §5 — no floating hints).
// help "" means the row above already explained it (the password of an account
// pair, where two sentences about one login would be noise).
func fieldRow(label, help string, field ui.Node) ui.Node {
	children := []ui.Node{
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ui.Text(ui.Val(label), ui.Style{
				Font: fontUI, Color: theme.Text2, Lines: 1, Width: ui.Pt(formLabelWidth),
			}),
			field,
		),
	}
	if help != "" {
		// The line sits under the field's own column, aligned with it, so it
		// reads as that field's sentence rather than as a caption for the form.
		children = append(children, ui.View(ui.ViewProps{
			Style: ui.Style{Padding: ui.Edges{Left: formLabelWidth + space2}},
		}, ui.Text(ui.Val(help), ui.Style{Font: fontNotice, Color: theme.Text2})))
	}
	return ui.View(ui.ViewProps{
		Style: ui.Style{Gap: space1, Align: ui.AlignStretch},
	}, children...)
}

// sectionActions is Test connection and Save. The Save's outcome appears above
// them as a line (probeLine draws the probe's own result; savedLine draws the
// confirmation a successful Save used to swallow).
func sectionActions(test, save func()) ui.Node {
	return ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
		ghostButtonTouch(ui.Val(testLabel), test, nil),
		ghostButtonTouch(ui.Val(saveLabel), save, nil),
	)
}

// savedLine is the Save confirmation: one line in the secondary color saying the
// window is on the endpoint that was just saved. It is a signal so it can be
// cleared the moment the fields change or the sheet is reopened — a "Saved."
// left over from last time is a claim about the wrong endpoint.
func savedLine(saved *signal.Signal[string]) ui.Node {
	return ui.Show(signal.Func(func() bool { return saved.Get() != "" }), func() ui.Node {
		return ui.Text(saved, ui.Style{Font: fontNotice, Color: theme.Done})
	})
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
			// The command yields, the button does not: on the settings sheet the
			// block is narrower than the main area, and a long command used to
			// squeeze Copy down to "C…" — a button whose word is cut is a button
			// nobody presses (M157-U4 §2, found by the real-window probe: it
			// clicked where "Copy" was and hit the pane behind the sheet).
			ui.Text(cmd, ui.Style{Font: fontMono, Color: theme.Text2, Lines: 1, Grow: 1, Shrink: 1}),
			ui.View(ui.ViewProps{Style: ui.Style{Shrink: ui.NoShrink}},
				ghostButtonTouch(ui.Val(copyLabel), func() { ui.Copy(cmd.Get()) }, nil)),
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
	caption := signal.Func(func() string { return i18n.Sf(i18n.KeyHubTokenCaption, hint.Get().Path) })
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
