package main

// The views: two panes, the header above the transcript, and the composer
// under it (docs/DESIGN.md §3–§4).
//
// Nothing here spells out a color, a radius or a size: those are tokens in
// app/theme.go. What a view does — which signals it reads, what a press
// calls — is the same as before this milestone.

import (
	"time"

	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// ── the pieces every view is made of ───────────────────────────────────────

// hairline is a 1px rule: the only divider this design has. Layering is
// bg → panel → elevated, never a shadow (§1).
func hairline() ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{Height: ui.Pt(hairlineWidth), Background: theme.Hairline}})
}

// edge is the 1px rule between the sidebar and the transcript.
func edge() ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{Width: ui.Pt(hairlineWidth), Background: theme.Hairline}})
}

// hoverFill is a view's fill under the pointer. One pointer per view, made
// where the view is made: a style that changes shape on every render would
// restyle for nothing.
func hoverFill() *ui.Style { return &ui.Style{Background: theme.Hover} }

// ghostButton is the quiet button at the desktop's shape: no border, no fill,
// the secondary text color, and a fill only while the pointer is over it (§4).
//
// It is a View with a Text in it, not a ui.Button: a Button keeps the
// platform's look — the browser's and GTK's blue link/button chrome, which is
// exactly the "default style" this milestone removes. The text stays a Text so
// a text-driven click (and the coordinator's automation) still finds it by its
// word.
//
// This one reads no window: it is the desktop's shape. A call site inside a
// component that has a state uses s.ghostButton (below) instead, because the
// phone's 48-point target and its "no hover" rule are facts about the window,
// not about the label.
func ghostButton(label signal.Accessor[string], onPress func(), disabled signal.Accessor[bool]) ui.Node {
	return quietButton(label, onPress, disabled, ghostPadV, ghostPadH, hoverFill(), 0)
}

// ghostButtonTouch is the same control measured against the window (mobile.go):
// a 48-point least edge on a phone, no hover fill there, the desktop's shape
// elsewhere. Every call site uses this one; ghostButton above is the desktop's
// shape and exists for the tests that render a single control.
func ghostButtonTouch(label signal.Accessor[string], onPress func(), disabled signal.Accessor[bool]) ui.Node {
	return quietButtonTouch(label, onPress, disabled)
}

// quietButton builds the quiet control at the desktop's shape (ghostButton).
// The window-aware one is quietButtonTouch.
func quietButton(label signal.Accessor[string], onPress func(), disabled signal.Accessor[bool], padV, padH float32, hover *ui.Style, least float32) ui.Node {
	return quietButtonWith(label, onPress, disabled, ui.Style{
		Padding:      ui.Symmetric(padV, padH),
		CornerRadius: radiusRow,
		Align:        ui.AlignCenter,
		Justify:      ui.JustifyCenter,
		Hovered:      hover,
		MinHeight:    minHeight(least),
	})
}

// quietButtonTouch is the same control measured against the window: a 48-point
// least edge on a phone (a floor, not a size — a label that needs more room
// still gets it) and no hover fill there.
func quietButtonTouch(label signal.Accessor[string], onPress func(), disabled signal.Accessor[bool]) ui.Node {
	return quietButtonWith(label, onPress, disabled, ui.StyleFunc(func() ui.Style {
		e := windowEnv()
		return ui.Style{
			Padding:      ui.Symmetric(ghostPadV, ghostPadH),
			CornerRadius: radiusRow,
			Align:        ui.AlignCenter,
			Justify:      ui.JustifyCenter,
			Hovered:      hoverFor(e),
			MinHeight:    minHeight(tapTarget(e, 0)),
		}
	}))
}

// quietButtonWith is the shared body: the press target, and the label that greys
// out rather than disappearing.
//
// It is a ui.Button, not a View with an OnPress, and that is M169-U5's fix rather
// than a style choice: on Linux a View with an OnPress has *no AT-SPI action at
// all* (measured — `get_action_iface()` reports 0 actions, and `do_action(0)`
// answers "No action with index 0"), so the settings button, Refresh, Copy, Done
// and every other quiet control could be pressed by a mouse and by nothing else.
// A screen reader could not press them; neither could this round's probe without
// guessing coordinates from OCR.
//
// ButtonPlain is the variant that keeps this design's look: the platform's
// button chrome is what M3-H3 removed, and `Variant: ui.ButtonPlain` is how that
// milestone's own newSessionButton kept its shape while staying a real button.
// The label is the button's Title (so it is what a screen reader says *and* what
// a text-driven click finds), and the colour rule for a disabled control stays
// here.
func quietButtonWith(label signal.Accessor[string], onPress func(), disabled signal.Accessor[bool], style ui.Styler) ui.Node {
	return ui.Button(ui.ButtonProps{
		Title:    label,
		OnPress:  onPress,
		Disabled: disabled,
		Variant:  ui.ButtonPlain,
		Style:    style,
	})
}

// minHeight is a least height as a style value: 0 means "the content decides",
// which ui.Pt(0) would not say (0 is a real height).
func minHeight(v float32) ui.Dim {
	if v <= 0 {
		return ui.Dim{}
	}
	return ui.Pt(v)
}

// minWidth is the same for the other axis: a short word in a chip ("src", "ok")
// is narrower than a thumb, and the contract's 48dp is both edges.
func minWidth(v float32) ui.Dim {
	if v <= 0 {
		return ui.Dim{}
	}
	return ui.Pt(v)
}

// pill is a chip: a capsule of hover fill with 11px secondary text (§4).
func pill(text signal.Accessor[string]) ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{
		Padding:      ui.Symmetric(space1, space2),
		CornerRadius: radiusPill,
		Background:   theme.Hover,
		Align:        ui.AlignCenter,
	}},
		ui.Text(text, ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1}),
	)
}

// externalChip is the row's mark for a session roost did not create: 11px
// tertiary text in a capsule of hover fill, after the meta line's time. Same
// shape as a pill, one step quieter — it is a fact about the row, not a control.
func externalChip() ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{
		Padding:      ui.Symmetric(0, space1),
		CornerRadius: radiusPill,
		Background:   theme.Hover,
		Align:        ui.AlignCenter,
		Shrink:       ui.NoShrink,
	}},
		ui.Text(ui.Val(rui.ExternalLabel()), ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1}),
	)
}

// dot is a session's status: a 6px circle in one of the four status tokens.
func dot(status func() proto.Status) ui.Node {
	return ui.View(ui.ViewProps{Style: ui.StyleFunc(func() ui.Style {
		return ui.Style{
			Width:        ui.Pt(statusDotSize),
			Height:       ui.Pt(statusDotSize),
			CornerRadius: radiusDot,
			Background:   statusColor(status()),
			Shrink:       ui.NoShrink,
		}
	})})
}

// emptyState is the main area with nothing in it: a 34px line and one hint
// under it, centred, with the window's own gray behind it (§4), plus the ways
// out of that state when it has any: without one, a phone whose session column
// opens put away has no door into settings at all (M147-F5).
func emptyState(title string, hint signal.Accessor[string], extra ui.Node) ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{
		Grow:     1,
		Align:    ui.AlignCenter,
		Justify:  ui.JustifyCenter,
		Padding:  ui.All(space6),
		MinWidth: ui.Pt(0),
	}},
		ui.Column(ui.Style{Gap: space3, Align: ui.AlignCenter},
			ui.Text(ui.Val(title), ui.Style{Font: fontDisplay, Color: theme.Text, TextAlign: ui.TextCenter}),
			ui.Text(hint, ui.Style{Font: fontUI, Color: theme.Text2, TextAlign: ui.TextCenter}),
			extra,
		),
	)
}

// ── the left pane ──────────────────────────────────────────────────────────

// sideItem is one row of the session list: a group's header, or a session.
//
// The list is a flat list of these rather than a List with sections: a row is a
// row, so a header is a row the list recycles like any other (and the order the
// sidebar shows is the order of this slice, nothing else).
type sideItem struct {
	// group is the header's title; "" for a session.
	group string
	sess  proto.Session
}

// key is the list's recycling key: a header keeps its place as long as its
// group is on screen, and a session is keyed by its id, so a status change
// reorders rows without losing the selected one or the scroll position.
func (it sideItem) key() string {
	if it.group != "" {
		return "group:" + it.group
	}
	return "session:" + it.sess.ID
}

// sessionGroups is the sidebar's grouping, in the order Alma and Codex put it
// (M3-H5 §3): what waits on a human, then what works, then what finished, then
// everything else. Idle and Unknown are one group — neither is an action — and a
// session whose status the source cannot tell lands there too (PLAN.md D2).
//
// The titles are app/copy.go's words, read when this is called (M169-U5): a
// package-level slice would freeze them at start-up, in whichever language the
// process happened to start in.
func sessionGroups() []struct {
	title    string
	statuses []proto.Status
} {
	return []struct {
		title    string
		statuses []proto.Status
	}{
		{groupBlockedTitle, []proto.Status{proto.StatusBlocked}},
		{groupWorkingTitle, []proto.Status{proto.StatusWorking}},
		{groupDoneTitle, []proto.Status{proto.StatusDone}},
		{groupIdleTitle, []proto.Status{proto.StatusIdle, proto.StatusUnknown}},
	}
}

// groupOf is the title of the group a status belongs to.
func groupOf(status proto.Status) string {
	groups := sessionGroups()
	for _, g := range groups {
		for _, s := range g.statuses {
			if status == s {
				return g.title
			}
		}
	}
	return groups[len(groups)-1].title // an empty or unknown status
}

// sideRows groups the sessions: each non-empty group is a header row followed
// by its sessions, in the list's own order (the source's, most recent activity
// first), so grouping never reorders within a group. An empty group has no
// header: nothing to say about it.
func sideRows(sessions []proto.Session) []sideItem {
	groups := sessionGroups()
	out := make([]sideItem, 0, len(sessions)+len(groups))
	for _, g := range groups {
		var in []sideItem
		for _, sess := range sessions {
			if groupOf(sess.Status) == g.title {
				in = append(in, sideItem{sess: sess})
			}
		}
		if len(in) == 0 {
			continue // an empty group: no header
		}
		out = append(out, sideItem{group: g.title})
		out = append(out, in...)
	}
	return out
}

// sessionsPane is the left column: Refresh and New session, then the session
// list, grouped (M3-H5 §3). It is 264 points wide, on the panel step, closed by
// a 1px rule.
//
// M155-U2: the column is the window's L1 pane — the panel step at glassPane's
// alpha, with the rim light at its top edge. The sessions scroll over it, so
// the pane is the surface and the rows are cards on it.
func sessionsPane(s *state, env signal.Accessor[ui.Environment]) ui.Node {
	rows := signal.Func(func() []sideItem { return sideRows(s.sessions.Get()) })
	return ui.Column(ui.StyleFunc(func() ui.Style {
		e := windowEnv()
		pane := paneFill(listPaneTint(e))
		st := ui.Style{
			Background: pane.Background,
			Gradient:   pane.Gradient,
			Material:   pane.Material,
			Padding:    ui.Symmetric(space3, space3),
			Gap:        space2,
		}
		// The column is 264 points on a desktop; on a phone it is the screen
		// while it is open (main.go's listOnly), so it takes the width. Its tint
		// is the phone's elevated step so it reads as a surface over the backdrop
		// (mobile.go listPaneTint).
		if isPhone(e) {
			st.Grow = 1
		} else {
			st.Width = ui.Pt(sidebarWidth)
		}
		return st
	}),
		ui.Row(ui.Style{Gap: space1, Align: ui.AlignCenter},
			// On a phone the column is the screen, so the toggle that put the
			// transcript away is here, where the reader's thumb is (main.go's
			// listOnly).
			ui.Show(signal.Func(func() bool { return isPhone(windowEnv()) }), func() ui.Node {
				return ghostButtonTouch(ui.Val(sidebarLabel), func() { s.toggleSidebar() }, nil)
			}),
			ui.View(ui.ViewProps{Style: ui.Style{Grow: 1}}),
			ghostButtonTouch(ui.Val(refreshLabel), func() { s.loadSessions() }, nil),
			newSessionButton(s),
		),
		// M3-H6 §1: the settings entry is the sidebar's, above the list. It was
		// the header's "Hub" button; the hub is one of the two endpoints it now
		// edits, not the whole of it.
		ui.Row(ui.Style{Gap: space1, Align: ui.AlignCenter},
			ghostButtonTouch(ui.Val(settingsLabel), func() { s.openSettings() }, nil),
		),
		// M22-S1: the field asks the agent's own index. It exists only over a
		// channel that can search, and while a query is on screen the results
		// replace the session list below (search.go).
		searchField(s),
		// M20-H11: which of the hub's agents the list below belongs to. Above
		// the list, because it is what the list is list of. Absent for a hub
		// with one adapter, and for every direct (non-hub) source.
		agentsSection(s),
		ui.Show(s.searchRan, func() ui.Node {
			return searchResults(s, env)
		}, func() ui.Node {
			return ui.Column(ui.Style{Gap: space1, Grow: 1},
				ui.Show(s.loading, func() ui.Node {
					return ui.Text(ui.Val(loadingText), ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1, Padding: ui.Symmetric(0, space1)})
				}),
				// M148-F6: a failure the main area explains in full (a 503 with
				// its repair command) is not repeated here as a 4-line label.
				ui.Show(signal.Func(func() bool {
					err := s.listErr.Get()
					explained := s.repair.Get().Text != ""
					return err != "" && !explained
				}), func() ui.Node {
					return ui.Text(s.listErr, ui.Style{Font: fontMeta, Color: theme.Blocked, Lines: 4, Padding: ui.Symmetric(0, space1)})
				}),
				ui.List(ui.ListProps{
					Appearance: ui.ListBare,
					Style:      ui.Style{Grow: 1},
				}, rows, sideItem.key, sideRow(s, env)),
			)
		}),
	)
}

// agentsSection is the hub's adapters in the sidebar (M20-H11): one row per
// agent the hub said it serves, the one this window reads in body text and a
// filled dot, the others in metadata gray.
//
// It does not exist when there is nothing to choose: one adapter (the only kind
// a direct source has), or a hub that did not answer GET /api/v1/agents. A
// switch with one position would be a control that does nothing, and D0 rule 8
// is about saying which channel you are on, not about decorating it.
func agentsSection(s *state) ui.Node {
	items := signal.Func(func() []hubAgent { return s.agents.Get() })
	return ui.Show(signal.Func(func() bool { return len(s.agents.Get()) > 1 }), func() ui.Node {
		return ui.Column(ui.Style{Gap: space1},
			ui.Text(ui.Val(agentsLabel), ui.Style{
				Font: fontMeta, Color: theme.Text3, Lines: 1, Padding: ui.Symmetric(0, space1),
			}),
			// The list's height follows the number of agents: a hub has as many
			// as it was started with, and they are all shown (no scrolling inside
			// a section this small).
			ui.List(ui.ListProps{
				Appearance: ui.ListBare,
				Style: ui.StyleFunc(func() ui.Style {
					return ui.Style{Height: ui.Pt(agentRowHeightNow(windowEnv()) * float32(len(s.agents.Get())))}
				}),
			}, items, func(a hubAgent) string { return a.key() }, agentRow(s)),
		)
	})
}

// deadAgentSuffix is what a row says when the hub reported that it could not
// open that adapter (M86-B18). The row stays pressable — the hub keeps a dead
// agent mounted on purpose, and its 503 carries the reason — but a name that
// cannot answer should not look like one that can. Its words are app/copy.go's.

// agentRow is one adapter: its name, a dot when it is the one being read, and a
// press that switches to it (main.go's selectAgent).
func agentRow(s *state) func(item signal.Accessor[hubAgent], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[hubAgent], _ signal.Accessor[int]) ui.Node {
		current := signal.Func(func() bool { return s.agentCurrent(item.Get()) })
		// The label and the reason are read once, before anything decides: a
		// signal.Func that skips a Get stops being re-run for it (M62-H32).
		text := signal.Func(func() string {
			a := item.Get()
			if a.dead() {
				return a.label() + deadAgentSuffix
			}
			return a.label()
		})
		dead := signal.Func(func() bool { return item.Get().dead() })
		return ui.View(ui.ViewProps{
			OnPress: func() { s.selectAgent(item.Get().Name) },
			Style: ui.StyleFunc(func() ui.Style {
				e := windowEnv()
				return ui.Style{
					Height:       ui.Pt(agentRowHeightNow(e)),
					Padding:      ui.Symmetric(0, space1),
					Gap:          space1,
					Align:        ui.AlignCenter,
					CornerRadius: radiusRow,
					Hovered:      hoverFor(e),
				}
			}),
		},
			ui.View(ui.ViewProps{Style: ui.StyleFunc(func() ui.Style {
				st := ui.Style{
					Width:        ui.Pt(statusDotSize),
					Height:       ui.Pt(statusDotSize),
					CornerRadius: radiusDot,
					Shrink:       ui.NoShrink,
				}
				if current.Get() {
					st.Background = theme.Text
				}
				return st
			})}),
			ui.Text(text, ui.StyleFunc(func() ui.Style {
				st := ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1}
				if current.Get() {
					st.Color = theme.Text
				}
				if dead.Get() {
					st.Color = theme.Blocked
				}
				return st
			})),
		)
	}
}

// sideRow draws one row of the sidebar: a group's header, or a session.
func sideRow(s *state, env signal.Accessor[ui.Environment]) func(item signal.Accessor[sideItem], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[sideItem], _ signal.Accessor[int]) ui.Node {
		header := signal.Func(func() bool { return item.Get().group != "" })
		return ui.Show(header,
			func() ui.Node { return groupHeader(item) },
			func() ui.Node {
				return sessionRow(s, env, signal.Func(func() proto.Session { return item.Get().sess }))
			})
	}
}

// groupHeader is a group's title: 11px in the tertiary color, on the left, 12
// above and 4 below (M3-H5 §3). It is a row, not a rule: the group is said in
// words, and the rows under it are the same rows as before.
func groupHeader(item signal.Accessor[sideItem]) ui.Node {
	return ui.View(ui.ViewProps{Style: ui.Style{
		Padding: ui.Edges{Top: space3, Bottom: space1},
	}},
		ui.Text(signal.Func(func() string { return item.Get().group }),
			ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1}),
	)
}

// sessionRow is one row: 52 points, two lines, a 6px status dot, and a 2px bar
// at the start of the selected one (§4). No card, no outline: a fill only.
//
// The bar is 44 points tall — the row's height less 4 above and below, so it
// reads as a bar inset in the row, not as a full-height edge — and radius 1, a
// rounded end rather than a cut one.
func sessionRow(s *state, env signal.Accessor[ui.Environment], item signal.Accessor[proto.Session]) ui.Node {
	selected := signal.Func(func() bool { return s.selected.Get() == item.Get().ID })
	return ui.View(ui.ViewProps{
		OnPress: func() { s.pickSession(item.Get().ID, env) },
		Style: ui.StyleFunc(func() ui.Style {
			e := windowEnv()
			st := ui.Style{
				Height:       ui.Pt(rowHeightFor(e, sessionRowHeight)),
				Padding:      ui.Symmetric(space2, space3),
				Gap:          lineGap,
				CornerRadius: radiusRow,
				Hovered:      hoverFor(e),
			}
			// M155-U2: the selected row is the one L3 surface in the list —
			// glass over the pane's tint, not a flat fill, so the row reads as
			// sitting *on* the column rather than as a differently colored part
			// of it.
			if selected.Get() {
				st.Background = theme.Selected
				st.Gradient = liquidFill(glassLiquid, theme.Selected, glassLiquid.Alpha, false)
			}
			return st
		}),
	},
		ui.Show(selected, func() ui.Node {
			return ui.View(ui.ViewProps{Style: ui.Style{
				Absolute:     true,
				Left:         ui.Pt(0),
				Top:          ui.Pt(space1),
				Bottom:       ui.Pt(space1),
				Width:        ui.Pt(selectionBarWidth),
				CornerRadius: radiusBar,
				Background:   theme.Accent,
			}})
		}),
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ui.Text(signal.Func(func() string { return rui.SessionTitle(item.Get()) }),
				ui.Style{Font: fontTitle, Color: theme.Text, Lines: 1, Grow: 1}),
			dot(func() proto.Status { return item.Get().Status }),
		),
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			ui.Text(signal.Func(func() string { return rui.SessionMeta(item.Get(), time.Now()) }),
				ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1}),
			// D0 rule 8: say which sessions roost does not own, on the row
			// itself, after the time (docs/M2-D0.md §3).
			ui.Show(signal.Func(func() bool { return rui.External(item.Get()) }), func() ui.Node {
				return externalChip()
			}),
		),
	)
}

// ── the right pane ─────────────────────────────────────────────────────────

// header is the transcript's 44px strip: the session's title, the channel tag,
// the count, and — in a narrow window — the sidebar's toggle. It ends in a 1px
// rule.
func header(s *state, env signal.Accessor[ui.Environment]) ui.Node {
	narrow := signal.Func(func() bool { return env.Get().Width < phoneWindow })
	tag := signal.Func(func() string {
		// Two facts, one tag: where the sessions come from and what its verdict
		// is (M3-H6/M16-H7), then — when the hub said the agent behind it has no
		// event subscription — that this channel will not move on its own
		// (M96-S13), and when the hub serves more than one adapter, which one
		// this window is reading (M152-C4). Every input is read before they are
		// combined, or this framework stops listening to the ones an early
		// return skipped.
		label := s.channel.Get()
		st := s.conn.Get()
		pushes := !s.pushOff.Get()
		agents := s.agents.Get()
		current := s.agentName.Get()
		return pushTag(stateTag(agentTag(label, agents, current), st), st, pushes)
	})
	return ui.Column(ui.Style{Gap: 0},
		ui.Row(ui.StyleFunc(func() ui.Style {
			surface := headerSurface(env.Get())
			return ui.Style{
				Height:     ui.Pt(rowHeightFor(env.Get(), headerHeight)),
				Padding:    ui.Symmetric(0, space4),
				Gap:        space2,
				Align:      ui.AlignCenter,
				Background: surface.Background,
				Gradient:   surface.Gradient,
				Material:   surface.Material,
			}
		}),
			ui.Show(narrow, func() ui.Node {
				return ghostButtonTouch(ui.Val(sidebarLabel), func() { s.toggleSidebar() }, nil)
			}),
			ui.Text(signal.Func(func() string { return s.selectedTitle() }),
				ui.Style{Font: fontHeader, Color: theme.Text, Lines: 1, Grow: 1}),
			// M25-I1: stop the turn the selected session is running. It is here,
			// under the title of that session, because it is a fact about this
			// session and not about the draft in the composer. Shown only while
			// there is a turn to stop on a channel that can stop one
			// (interrupt.go); greyed while the ask is in flight.
			ui.Show(s.stopShown(), func() ui.Node {
				return ui.Button(ui.ButtonProps{
					Title:    ui.Val(stopLabel),
					OnPress:  func() { s.interruptSelected() },
					Disabled: s.stopDisabled(),
					Variant:  ui.ButtonPlain,
					Style: ui.Style{
						Height:  ui.Pt(sendButtonSize),
						Padding: ui.Symmetric(0, space2),
						Font:    fontButton,
						Color:   theme.Text2,
					},
				})
			}),
			// M57-H29: ask for the read with the tool bodies the plain one cuts.
			// Shown only over a channel that has that second read (source.go's
			// Expander) and only once a session is picked, because it is a fact
			// about this transcript. Filled while it is on, so which read is on
			// screen is visible without pressing it again.
			// M60-B9: and only while the channel says its own read cuts something —
			// a hub over Hermes never does, and the hub reports that per adapter.
			ui.Show(signal.Func(func() bool {
				// Read every input before combining them. `a && b()` skips the
				// reads after the first false, and this framework treats a signal
				// it did not read as one it does not listen to — so on a channel
				// whose read does not cut, the window stopped listening to the
				// selection, and switching back to a cutting channel left the
				// switch gone for good (M61-H31; without this the new uitest
				// fails every time).
				canExpand := s.canExpand.Get()
				cuts := s.expandsToolText()
				picked := s.selected.Get() != ""
				return canExpand && cuts && picked
			}), func() ui.Node {
				return ui.Button(ui.ButtonProps{
					Title:   ui.Val(fullOutputLabel),
					OnPress: func() { s.toggleExpand() },
					Variant: ui.ButtonPlain,
					Style: ui.StyleFunc(func() ui.Style {
						st := ui.Style{
							Height:  ui.Pt(sendButtonSize),
							Padding: ui.Symmetric(0, space2),
							Font:    fontButton,
							Color:   theme.Text2,
						}
						if s.trExpand.Get() {
							st.Color = theme.Text
							st.Background = theme.Selected
						}
						return st
					}),
				})
			}),
			// D0 rule 8: which channel this window is on, left of the count. A
			// fact, not a control: 11px tertiary, no press target. M3-H6 §4:
			// the tag names the address; M16-H7 makes the suffix say which
			// failure it is — (offline) for nothing answering, (token) for a
			// refused token.
			ui.Show(signal.Func(func() bool { return tag.Get() != "" }), func() ui.Node {
				return ui.Text(tag, ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1, Shrink: ui.NoShrink})
			}),
			// The count is a fact about the list. While the channel is unavailable
			// there is no list to count, and "0 sessions" would be a claim roost
			// cannot make (M3-H6 §3). An empty list that was actually read still
			// says 0: that one is a fact.
			//
			// M86-B18 adds the two cases where an empty list is not a fact: a read
			// is in flight (a switch starts one, and the previous agent's list went
			// with the previous agent), or the read failed and left its sentence
			// below. "0 sessions" over a failure says "you have none" about a
			// question nobody answered.
			ui.Show(signal.Func(func() bool {
				// Every input is read before they are combined (app/reads_test.go).
				unavailable := s.conn.Get().unavailable()
				empty := len(s.sessions.Get()) == 0
				loading := s.loading.Get()
				failed := s.listErr.Get() != ""
				return !unavailable && !(empty && (loading || failed))
			}), func() ui.Node {
				return ui.Text(signal.Func(func() string { return rui.CountLabel(len(s.sessions.Get())) }),
					ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1, Shrink: ui.NoShrink})
			}),
		),
		hairline(),
	)
}

// transcriptPane is the right column: the header, the empty state or the
// transcript, and the composer under both.
func transcriptPane(s *state, env signal.Accessor[ui.Environment]) ui.Node {
	unavailable := signal.Func(func() bool { return s.conn.Get().unavailable() })
	online := signal.Func(func() bool { return !unavailable.Get() })
	// Every input is read before they are combined: a Get skipped by && leaves
	// that signal unwatched for the rest of this run (app/reads_test.go).
	hasTarget := signal.Func(func() bool {
		up := online.Get()
		composable := s.canCompose()
		return up && composable
	})
	return ui.Column(ui.Style{Grow: 1},
		header(s, env),
		// The web build with no hub yet: say what to do, not nothing. This is the
		// state M3-H1 could only report as an error (docs/M3-H1.md §3.1).
		//
		// M147-F5: and give it a door. On a phone the session column opens put
		// away (M78-B15), so the sidebar's Settings entry is off-screen and this
		// notice was the whole screen — a first run on a phone could not reach the
		// only panel that sets a hub. The button is the same one the connect pane
		// uses, and it is here rather than only there because "no hub yet" is not
		// an unavailable channel: there is no address to fail at.
		ui.Show(signal.Func(func() bool { return !s.connected.Get() }), func() ui.Node {
			return emptyState(hubNeededText, ui.Val(hubNeededHint), ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
				ghostButtonTouch(ui.Val(openSettingsLabel), func() { s.openSettings() }, nil),
			))
		}),
		// M3-H6 §3: the channel is unavailable — nothing answered, or the token
		// was refused. The guidance owns the main area — no list, no count, no
		// composer under a transcript there is none of.
		ui.Show(signal.Func(func() bool {
			connected := s.connected.Get()
			down := unavailable.Get()
			return connected && down
		}), func() ui.Node {
			return connectPane(s)
		}),
		// M148-F6: the fourth answer. The hub answered 503 because the agent
		// behind it is not running — the address and the token are fine, so this
		// is neither "connect to it" nor "the token". It used to be a 4-line gray
		// sentence in the sidebar's error label, which made the one actionable
		// part of the answer (the command that starts the missing service)
		// unselectable and uncopyable. It gets the main area and a Copy button.
		ui.Show(signal.Func(func() bool {
			connected := s.connected.Get()
			up := online.Get()
			text := s.repair.Get().Text
			return connected && up && text != ""
		}), func() ui.Node {
			return repairPane(s)
		}),
		ui.Show(signal.Func(func() bool {
			connected := s.connected.Get()
			up := online.Get()
			composable := s.canCompose()
			// Read before combining (app/reads_test.go): the repair pane owns the
			// main area, and "Pick a session" under it would be a second answer to
			// the same moment.
			repairing := s.repair.Get().Text != ""
			return connected && up && !composable && !repairing
		}), func() ui.Node {
			// The hint names a place, so it has to name the place that exists:
			// in a narrow window the column is behind the header's button, not
			// on the left (M78-B15).
			return emptyState(pickText, signal.Func(func() string {
				width := env.Get().Width
				open := s.sidebarOpen.Get()
				if width >= phoneWindow || open {
					return pickHint
				}
				return pickHintNarrow
			}), ui.Row(ui.Style{}))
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
			// The reading column: 760 at most, centred; the whole width in a
			// narrow window (§3).
			return ui.Row(ui.Style{Grow: 1, Justify: ui.JustifyCenter},
				ui.Column(ui.StyleFunc(func() ui.Style {
					st := ui.Style{Grow: 1, Padding: ui.Symmetric(0, space4), Gap: space1}
					if env.Get().Width >= wideWindow {
						st.MaxWidth = ui.Pt(transcriptMaxWidth)
					}
					return st
				}),
					ui.Show(s.trLoading, func() ui.Node {
						return ui.Text(ui.Val(loadingText), ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1})
					}),
					ui.Show(signal.Func(func() bool { return s.trErr.Get() != "" }), func() ui.Node {
						return ui.Text(s.trErr, ui.Style{Font: fontMeta, Color: theme.Blocked, Lines: 4})
					}),
					s.trList,
				),
			)
		}),
		// M21-A1: the blocked turn is answered here, between the transcript and
		// the composer — the one place a person can act without leaving the
		// session they are reading.
		ui.Show(online, func() ui.Node { return approvalsPane(s) }),
		ui.Show(online, func() ui.Node { return composer(s) }),
		// U3: the clearance under the main action area (mobile.go). A phone
		// keeps 96 points free of the system's gesture bar; a desktop keeps none.
		bottomSpacer(),
	)
}

// composer is the input under the transcript: the turn's error (or the notice
// that it was cancelled), the external-session confirmation, a borderless
// multi-line field on the elevated step, a chip, and the one filled control —
// the send circle (§4). Cmd/Ctrl+Enter sends too, and Esc disarms a confirmation
// (the KeyMap sits on the composer, so the key reaches it from the field inside).
// Its 12-point padding is what puts the circle 12 from the container's bottom
// and right edges.
func composer(s *state) ui.Node {
	// M155-U2: the composer is the window's one L2 card — the elevated step at
	// glassCard's alpha over the window, radius 20, a lit top rim.
	card := cardGlass(theme.Elevated, radiusComposer)
	return ui.View(ui.ViewProps{
		Keys: ui.KeyMap{
			ui.Cmd("enter"): func() { s.send() },
			{Key: "escape"}: func() { s.clearConfirm() },
		},
		Style: ui.StyleFunc(func() ui.Style {
			return ui.Style{
				Margin:       composerMargin(windowEnv()),
				Padding:      ui.Symmetric(space3, space3),
				Gap:          space2,
				MinHeight:    ui.Pt(composerMinHeight),
				Background:   card.Background,
				Gradient:     card.Gradient,
				Material:     card.Material,
				CornerRadius: card.CornerRadius,
				BorderWidth:  card.BorderWidth,
				BorderColor:  card.BorderColor,
				Align:        ui.AlignStretch,
				// U3: the composer never gives up its content. On a phone its
				// least height (96) is smaller than what it holds (a 48-point
				// field, a 48-point button row, 12 of padding each way), and a
				// flex item that is allowed to shrink settles at its minimum and
				// lets the field and the send circle hang out of the card.
				Shrink: ui.NoShrink,
			}
		}),
	},
		ui.Show(signal.Func(func() bool { return s.sendErr.Get() != "" }), func() ui.Node {
			return ui.Text(s.sendErr, ui.Style{Font: fontMeta, Color: theme.Blocked, Lines: 4})
		}),
		// M94-S11: the read-only fact, before the press. A hub over an adapter
		// without a send bit (claude) says `send:false`; an older press-time path
		// learns it from the 501. Either way the field stays where it is, inert,
		// and this line says why — not an error to retry.
		ui.Show(s.sendOff, func() ui.Node {
			return ui.Text(ui.Val(sendOffText), ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 2})
		}),
		// M2-D0: an external session takes a second press, and this is the line
		// that says so — 12px, working color, gone the moment anything changes.
		ui.Show(signal.Func(func() bool { return s.armed() }), func() ui.Node {
			return ui.Text(ui.Val(externalConfirmTxt),
				ui.Style{Font: fontNotice, Color: theme.Working, Lines: 2})
		}),
		ui.TextField(ui.TextFieldProps{
			Value:       s.draft,
			Placeholder: ui.Val(placeholder),
			Multiline:   true,
			Plain:       true, // no border, no fill: the composer's own box is the field's
			ReturnKey:   ui.ReturnSend,
			Disabled:    s.composerDisabled(),
			Style: ui.Style{
				Grow:      1,
				Lines:     8,
				MinHeight: ui.Pt(fieldMinHeight),
				Font:      fontBody,
				Color:     theme.Text,
			},
		}),
		ui.Row(ui.Style{Gap: space2, Align: ui.AlignCenter},
			composerChip(s),
			ui.View(ui.ViewProps{Style: ui.Style{Grow: 1}}),
			ui.Show(s.sending, func() ui.Node {
				return ui.Text(ui.Val(sendingLabel),
					ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1})
			}),
			cancelButton(s),
			sendButton(s),
		),
	)
}

// composerChip is the "agent · source" chip of the session being written to;
// a new session has none yet, so it shows nothing.
func composerChip(s *state) ui.Node {
	return ui.Show(signal.Func(func() bool {
		_, ok := s.selectedSession()
		return ok
	}), func() ui.Node {
		sess, _ := s.selectedSession()
		return pill(ui.Val(rui.SessionChip(sess)))
	})
}

// cancelButton stops the running turn. It stays on screen while nothing runs
// (disabled) rather than appearing and disappearing: the composer's controls
// keep their places.
func cancelButton(s *state) ui.Node {
	return ui.Button(ui.ButtonProps{
		Title:    ui.Val(cancelLabel),
		OnPress:  func() { s.cancelSend() },
		Disabled: s.cancelDisabled(),
		Variant:  ui.ButtonPlain,
		Style: ui.StyleFunc(func() ui.Style {
			return ui.Style{
				Height:  ui.Pt(touchTarget(windowEnv())),
				Padding: ui.Symmetric(0, space2),
				Font:    fontButton,
				Color:   theme.Text2,
			}
		}),
	})
}

// sendButton is the single filled control: a 32×32 circle (radius 999, so it
// is round at any size), the accent color, and an icon rather than a word — ↑
// to send, ■ while a turn runs (§4).
//
// It is a pressable View rather than a ui.Button because a platform button
// cannot be 32 points wide on Linux: GTK gives a button 16 points of padding and
// 1 of border on each side, so 34 is its least width, and a 32-wide GtkButton
// hands its label -2 — `attempt to allocate GtkLabel … width -2`
// (docs/M3-H5.md §1). A pressable View is still a button to a screen reader
// (Asuka makes one of it), and Label is its name: "Send" is what a screen reader
// and the automation call it, while the glyph is what is drawn.
//
// Disabled — no target, or a turn already running — it is the hover step with a
// tertiary glyph: there, and doing nothing (send() is the guard, not the
// platform's sensitivity). Armed — an external session waiting for its second
// press (M2-D0) — it is the working color: the same circle, in the one color
// that means "not yet, look at me".
func sendButton(s *state) ui.Node {
	glyph := signal.Func(func() string {
		if s.sending.Get() {
			return stopIcon
		}
		return sendIcon
	})
	// M155-U2: the one filled control is the L3 layer — a lit rim over the
	// accent, brighter while the press is down. A disabled circle is the hover
	// step with no gradient: there, and doing nothing.
	press := ui.NewInteraction()
	return ui.View(ui.ViewProps{
		OnPress:     func() { s.send() },
		Interaction: press,
		Label:       ui.Val(sendLabel),
		Style: ui.StyleFunc(func() ui.Style {
			size := touchTarget(windowEnv())
			st := ui.Style{
				Width:        ui.Pt(size),
				Height:       ui.Pt(size),
				CornerRadius: radiusPill,
				Padding:      ui.All(0),
				Background:   theme.Accent,
				Align:        ui.AlignCenter,
				Justify:      ui.JustifyCenter,
				Shrink:       ui.NoShrink,
			}
			if s.sendDisabled().Get() {
				st.Background = theme.Hover
				return st
			}
			if s.armed() {
				st.Background = theme.Working
			}
			st.Gradient = liquidFill(glassLiquid, st.Background, 1, press.Pressed())
			return st
		}),
	},
		ui.Text(glyph, ui.StyleFunc(func() ui.Style {
			st := ui.Style{Font: fontIcon, Color: theme.OnAccent, Lines: 1}
			if s.sendDisabled().Get() {
				st.Color = theme.Text3
			}
			return st
		})),
	)
}

// newSessionButton follows the same send capability as the composer. A native
// disabled control also exposes the unavailable action to accessibility hosts.
func newSessionButton(s *state) ui.Node {
	return ui.Button(ui.ButtonProps{
		Title:   ui.Val(newLabel),
		OnPress: func() { s.newSession() },
		Disabled: signal.Func(func() bool {
			sending := s.sending.Get()
			off := s.sendOff.Get()
			return sending || off
		}),
		Variant: ui.ButtonPlain,
		Style: ui.StyleFunc(func() ui.Style {
			e := windowEnv()
			return ui.Style{
				Padding:      ui.Symmetric(ghostPadV, ghostPadH),
				CornerRadius: radiusRow,
				Font:         fontButton,
				Color:        theme.Text2,
				// A platform button sizes itself to its label plus its own
				// padding: 44 points on a phone, four under the target.
				MinHeight: minHeight(tapTarget(e, 0)),
			}
		}),
	})
}

// composerDisabled is the field's state: no target (nothing selected and no new
// session being composed), a turn in flight, or a channel that cannot send at
// all (M94-S11). A sending turn keeps the text visible but not editable, so the
// user can still copy it.
func (s *state) composerDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool {
		sending := s.sending.Get()
		composable := s.canCompose()
		// Read before it is combined: a short-circuit would stop watching it.
		off := s.sendOff.Get()
		return sending || !composable || off
	})
}

// sendDisabled gates Send: no target, a channel that cannot send, or a turn
// already running.
func (s *state) sendDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool {
		sending := s.sending.Get()
		composable := s.canCompose()
		off := s.sendOff.Get()
		return sending || !composable || off
	})
}

// cancelDisabled gates Cancel: only a running turn can be cancelled.
func (s *state) cancelDisabled() signal.Accessor[bool] {
	return signal.Func(func() bool { return !s.sending.Get() })
}

// ── the transcript ─────────────────────────────────────────────────────────

// transcriptRow renders one event: prose, or a tool line folded to one row.
// Blocks are separated by space, never by a rule; a new question gets more of
// it (§4).
func transcriptRow(s *state) func(item signal.Accessor[row], _ signal.Accessor[int]) ui.Node {
	return func(item signal.Accessor[row], _ signal.Accessor[int]) ui.Node {
		ev := func() proto.Event { return item.Get().Ev }
		return ui.View(ui.ViewProps{Style: ui.StyleFunc(func() ui.Style {
			st := ui.Style{Padding: ui.Edges{Top: blockGap, Bottom: blockGap}, Gap: space1}
			if ev().Type == proto.EventUserMessage {
				st.Padding.Top = space5 // a new round
			}
			return st
		})},
			// "You" / "Assistant" / "thinking"; tool lines have no author line.
			ui.Show(signal.Func(func() bool { return rui.Author(ev()) != "" }), func() ui.Node {
				return ui.Text(signal.Func(func() string { return rui.Author(ev()) }),
					ui.Style{Font: fontMeta, Color: theme.Text2, Lines: 1})
			}),
			ui.Show(signal.Func(func() bool { return rui.Foldable(ev()) }),
				func() ui.Node { return toolRow(s, item) },
				func() ui.Node { return proseRow(item) }),
		)
	}
}

// toolRow is a tool call or result: one monospaced line ("▸ web_search") in the
// tertiary color that brightens under the pointer, opening to its whole text in
// a rounded code block (§4). It used to open to the first 500 characters
// (M66-B10): a block the person had deliberately unfolded still ended in "…",
// and Copy copied that cut. The line has no horizontal padding, so its ▸ sits
// on the same left edge as the prose above it; only the press target's vertical
// padding is kept.
func toolRow(s *state, item signal.Accessor[row]) ui.Node {
	hover := ui.NewInteraction()
	open := signal.Func(func() bool { return s.open.Get()[item.Get().Idx] })
	return ui.Column(ui.Style{Gap: space1},
		ui.View(ui.ViewProps{
			OnPress:     func() { s.toggle(item.Get().Idx) },
			Interaction: hover,
			Style: ui.Style{
				Padding:      ui.Symmetric(toolPadV, 0),
				CornerRadius: radiusRow,
				Hovered:      hoverFill(),
			},
		},
			ui.Text(signal.Func(func() string {
				return rui.FoldLabel(item.Get().Ev, s.open.Get()[item.Get().Idx])
			}), ui.Style{Font: fontMono, Color: theme.Text3, Lines: 1}.
				When(hover.Hovered, ui.Style{Color: theme.Text2})),
		),
		ui.Show(open, func() ui.Node { return codeBlock(item) }),
	)
}

// codeBlock is an unfolded tool line: the elevated step, radius 12, a heading
// and a Copy button over it, and the text in the monospaced face — scrolling
// inside itself past 320 points.
//
// The heading carries the body's character count (M66-B10) because the block
// scrolls: a 46 KB body that continues past the fold and a body that was cut
// after one screen look identical, and the count is what separates them.
func codeBlock(item signal.Accessor[row]) ui.Node {
	ev := func() proto.Event { return item.Get().Ev }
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
			ui.Text(signal.Func(func() string { return rui.CodeHeading(ev()) }),
				ui.Style{Font: fontMeta, Color: theme.Text3, Lines: 1, Grow: 1}),
			ghostButton(ui.Val(copyLabel), func() { ui.Copy(rui.EventText(ev())) }, nil),
		),
		ui.Scroll(ui.ScrollProps{Style: ui.Style{MaxHeight: ui.Pt(codeMaxHeight)}},
			ui.Text(signal.Func(func() string { return rui.EventText(ev()) }),
				ui.Style{Font: fontMono, Color: theme.Text2}),
		),
	)
}

// proseRow is a message's or a thinking block's text: 15px body, and thinking
// is 13px tertiary, indented 12 (§4).
//
// A message is Markdown (S1): it is rendered as blocks, rebuilt when the text
// changes so a streaming reply typesets as it arrives. Thinking is not: it is
// the model's own scratch, shown as it wrote it.
func proseRow(item signal.Accessor[row]) ui.Node {
	ev := func() proto.Event { return item.Get().Ev }
	if rui.Muted(ev()) {
		return ui.Text(signal.Func(func() string { return ev().Text }), ui.Style{
			Font: fontUI, Color: theme.Text3, Padding: ui.Edges{Start: space3}})
	}
	return ui.Dynamic(func() ui.Node {
		return ui.Column(ui.Style{Gap: space2}, markdownNodes(ev().Text)...)
	})
}

// ── state the views read ───────────────────────────────────────────────────

// selectedSession is the session the transcript and the composer chip belong
// to, if one is selected. Read it in a signal.Func (it reads two signals).
func (s *state) selectedSession() (proto.Session, bool) {
	id := s.selected.Get()
	for _, sess := range s.sessions.Get() {
		if sess.ID == id {
			return sess, true
		}
	}
	return proto.Session{}, false
}

// selectedTitle is the transcript header: the selected session's title, or the
// new-session draft's.
func (s *state) selectedTitle() string {
	if s.newDraft.Get() {
		return newTitle
	}
	if sess, ok := s.selectedSession(); ok {
		return rui.SessionTitle(sess)
	}
	return s.selected.Get()
}
