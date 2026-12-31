package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/tasks"
)

// chatChangesState is the conversation page's view of the working tree's
// uncommitted changes. The summary drives the header button, and the panel
// opens the file list and lazily loads a file's diff on click.
type chatChangesState struct {
	key  core.SessionKey
	cwd  string
	mode string // "" is the unified colored diff, "split" is side-by-side

	rev       uint64
	busy      bool
	loading   bool
	loaded    bool
	lastLoad  time.Time
	pending   bool
	git       bool
	branch    string
	files     []tasks.ChangeFile
	truncated bool
	err       string

	open   bool
	scroll *ui.ScrollState

	patchPath    string
	patch        string
	patchErr     string
	patchLoaded  bool
	patchBusy    bool
	patchRev     uint64
	patchVersion uint64
}

func (a *App) chatChangesEnabled() bool {
	if a.settings == nil {
		return true
	}
	return a.settings.Get().ChatChanges
}

func (a *App) chatChangesSupported(s core.Session) bool {
	if strings.TrimSpace(s.Cwd) == "" || s.TerminalOnly {
		return false
	}
	if a.settings == nil {
		return true
	}
	src := a.sourceOf(s.Source)
	if src.Kind.ReadOnly() {
		return false
	}
	if isLocalSource(src) {
		return true
	}
	return (src.Transport == "ssh" && src.SSHHost != "") || (src.Transport == "relay-http" && src.Addr != "")
}

func relayKindName(kind core.SourceKind) string {
	switch kind {
	case core.KindHerdrTUI:
		return "herdr-tui"
	case core.KindHerdrCore:
		return "herdr-core"
	case core.KindHermes:
		return "hermes"
	}
	return string(kind)
}

// readChatChanges reads the working tree changes of the session's directory
// on the host that runs it.
func (a *App) readChatChanges(ctx context.Context, s core.Session) (tasks.WorktreeChanges, error) {
	src := a.sourceOf(s.Source)
	if isLocalSource(src) {
		return tasks.WorktreeChangesAt(ctx, s.Cwd), nil
	}
	switch {
	case src.Transport == "ssh" && src.SSHHost != "":
		remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
		return relay.FetchSSHWorktreeChanges(ctx, a.sshConfig(src, remoteAddr, remoteKind), s.Cwd)
	case src.Transport == "relay-http" && src.Addr != "":
		token := a.secret(secretOwner(src), "token")
		targetID := a.relayTargetFor(src, relayKindName(src.Kind))
		return relay.FetchRelayWorktreeChanges(ctx, src.Addr, token, targetID, s.Cwd)
	}
	return tasks.WorktreeChanges{Git: false, Note: "not a git repository"}, nil
}

func (a *App) readChatChangesPatch(ctx context.Context, s core.Session, rel string) (string, error) {
	src := a.sourceOf(s.Source)
	if isLocalSource(src) {
		return tasks.WorktreePatchAt(ctx, s.Cwd, rel)
	}
	switch {
	case src.Transport == "ssh" && src.SSHHost != "":
		remoteAddr, remoteKind, _, _ := sshTunnelTargets(src)
		return relay.FetchSSHWorktreePatch(ctx, a.sshConfig(src, remoteAddr, remoteKind), s.Cwd, rel)
	case src.Transport == "relay-http" && src.Addr != "":
		token := a.secret(secretOwner(src), "token")
		targetID := a.relayTargetFor(src, relayKindName(src.Kind))
		return relay.FetchRelayWorktreePatch(ctx, src.Addr, token, targetID, s.Cwd, rel)
	}
	return "", nil
}

func (a *App) resetChatChanges() {
	mode := a.chatChanges.mode
	a.chatChanges = chatChangesState{mode: mode}
}

func (a *App) resetChatChangesPatch() {
	st := &a.chatChanges
	st.patchRev++
	st.patchPath = ""
	st.patch = ""
	st.patchErr = ""
	st.patchLoaded = false
	st.patchBusy = false
	st.patchVersion++
}

// syncChatChangesSession binds the changes state to one conversation. The
// panel is temporary, so changing conversations closes it; the same session
// keeps its state and just refreshes.
func (a *App) syncChatChangesSession(s core.Session, has bool) {
	st := &a.chatChanges
	if !has {
		a.resetChatChanges()
		return
	}
	key := s.Key()
	if st.key == key && st.cwd == s.Cwd {
		return
	}
	mode := st.mode
	a.chatChanges = chatChangesState{key: key, cwd: s.Cwd, mode: mode}
	if a.chatChangesEnabled() && a.chatChangesSupported(s) {
		a.loadChatChanges(true)
	}
}

// requestChatChangesRefresh quietly rereads the open conversation's changes.
// It is throttled so transcript stream ticks do not spawn git on every event.
func (a *App) requestChatChangesRefresh() {
	if !a.chatChangesEnabled() || !a.hasSel.Peek() || a.terminalOnly() {
		return
	}
	s, ok := a.session()
	if !ok || !a.chatChangesSupported(s) {
		return
	}
	st := &a.chatChanges
	if st.key != s.Key() || st.cwd != s.Cwd {
		a.syncChatChangesSession(s, true)
		return
	}
	if st.busy || time.Since(st.lastLoad) < time.Second {
		return
	}
	a.loadChatChanges(false)
}

// loadChatChanges reads the working tree relative to HEAD. All git work runs
// off the UI thread and stale answers for a previous conversation are dropped.
func (a *App) loadChatChanges(force bool) {
	if !a.chatChangesEnabled() {
		return
	}
	s, ok := a.session()
	if !ok || !a.chatChangesSupported(s) {
		return
	}
	st := &a.chatChanges
	if st.key != s.Key() || st.cwd != s.Cwd {
		a.syncChatChangesSession(s, true)
		st = &a.chatChanges
	}
	if st.busy {
		if force {
			st.pending = true
		}
		return
	}
	if !force && !st.lastLoad.IsZero() && time.Since(st.lastLoad) < 900*time.Millisecond {
		return
	}
	st.rev++
	rev := st.rev
	key, cwd := s.Key(), s.Cwd
	st.busy = true
	if !st.loaded {
		st.loading = true
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	session := s
	go func() {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		data, err := a.readChatChanges(ctx, session)
		a.updateQuiet(func() {
			cur := &a.chatChanges
			if cur.rev != rev || cur.key != key || cur.cwd != cwd {
				return
			}
			cur.busy = false
			cur.loading = false
			cur.loaded = true
			cur.lastLoad = time.Now()
			if err != nil {
				cur.git = false
				cur.branch = ""
				cur.files = nil
				cur.truncated = false
				cur.err = err.Error()
				a.resetChatChangesPatch()
			} else {
				cur.git = data.Git
				cur.branch = data.Branch
				cur.files = data.Files
				cur.truncated = data.Truncated
				cur.err = ""
				if cur.patchPath != "" && !slices.ContainsFunc(cur.files, func(f tasks.ChangeFile) bool { return f.Path == cur.patchPath }) {
					a.resetChatChangesPatch()
				}
			}
			a.bump()
			if cur.pending {
				cur.pending = false
				a.loadChatChanges(true)
			}
		})
	}()
}

func (a *App) chatChangesTotals() (adds, dels int) {
	for _, f := range a.chatChanges.files {
		adds += f.Additions
		dels += f.Deletions
	}
	return adds, dels
}

func (a *App) chatChangesSummary() string {
	st := &a.chatChanges
	n := len(st.files)
	adds, dels := a.chatChangesTotals()
	if n == 1 {
		return fmt.Sprintf(S("changes.summaryOne"), adds, dels)
	}
	return fmt.Sprintf(S("changes.summary"), n, adds, dels)
}

func (a *App) chatChangesButtonKey() string {
	if !a.chatChangesEnabled() {
		return ""
	}
	s, ok := a.session()
	if !ok || !a.chatChangesSupported(s) {
		return ""
	}
	st := &a.chatChanges
	if st.key != s.Key() || st.cwd != s.Cwd || !st.loaded || !st.git || len(st.files) == 0 {
		return ""
	}
	adds, dels := a.chatChangesTotals()
	return fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%d", st.key.Source, st.key.ID, len(st.files), adds, dels)
}

func (a *App) chatChangesHeaderAction() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		return a.chatChangesButtonKey()
	}, func(key string) {
		if key == "" {
			return
		}
		adds, dels := a.chatChangesTotals()
		btn := ui.ButtonBase().Style(
			s.Width(a.actionSize()), s.Height(a.actionSize()), s.Padding(0), s.Align(s.Center), s.Justify(s.Center),
			s.Radius(RadiusPill), s.Hover(s.Background(hoverWashOf())),
			s.Pressed(s.Background(pressWashOf()), s.Scale(.96)), ui.Animate(colourTransition()),
		).Label(S("header.changes")).Tooltip(a.chatChangesSummary())
		btn.FocusRing(true)
		btn.Children(func() {
			a.chatChangesRing(a.actionSize()-Space4, len(a.chatChanges.files), adds, dels)
		})
		btn.OnClick(func() { a.openChatChangesPanel() })
	})
}

// chatChangesRing is the header's compact changes control: a ring split
// between additions and deletions by line ratio, with the changed-file count
// inside. The full count and line totals stay in the tooltip and panel.
func (a *App) chatChangesRing(size float32, files, adds, dels int) ui.Element {
	box := ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		stroke := max(float32(2), size/12)
		radius := min(r.W, r.H)/2 - stroke/2 - .5
		if radius < 1 {
			return
		}
		ring := progressCirclePath(cx, cy, radius)
		p.StrokePath(&ring, stroke, a.pal.Text2.Alpha(.20))
		total := adds + dels
		if total <= 0 {
			return
		}
		split := float32(adds) / float32(total)
		if split > 0 {
			p.StrokePath(ring.Trim(0, split), stroke, a.pal.Done)
		}
		if split < 1 {
			p.StrokePath(ring.Trim(split, 1), stroke, a.pal.Danger)
		}
	})
	fontSize := float32(10)
	if size >= 34 {
		fontSize = 11
	}
	box.Children(func() {
		ui.Text(strconv.Itoa(files)).Style(s.Font(MonoCode), s.FontSize(fontSize), s.FontWeight(s.Semibold), s.TextColor(a.pal.Text), s.MaxLines(1), s.NoShrink(true))
	})
	return box
}

// chatChangesPhoneAction is the phone's compact floating control under the
// header: the right band of a phone header has no room for another button, so
// the ring lives over the conversation instead.
func (a *App) chatChangesPhoneAction(top float32) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		if !a.phone() {
			return ""
		}
		return a.chatChangesButtonKey()
	}, func(key string) {
		if key == "" {
			return
		}
		adds, dels := a.chatChangesTotals()
		btn := ui.ButtonBase().Style(
			s.Position(s.Absolute), s.Top(top), s.Right(Space12), s.ZIndex(3),
			s.Width(TouchTarget), s.Height(TouchTarget), s.Padding(0), s.Align(s.Center), s.Justify(s.Center),
			s.Radius(RadiusPill), s.Pressed(s.Scale(.96)), ui.Animate(colourTransition()),
		).Label(S("header.changes")).Tooltip(a.chatChangesSummary())
		btn.Material(a.pal.glassSurface(.72, .66))
		btn = a.pal.Elevation(btn)
		btn.FocusRing(true)
		btn.Children(func() {
			a.chatChangesRing(TouchTarget-Space12, len(a.chatChanges.files), adds, dels)
		})
		btn.OnClick(func() { a.openChatChangesPanel() })
	})
}

func (a *App) openChatChangesPanel() {
	if !a.chatChangesEnabled() {
		return
	}
	st := &a.chatChanges
	if st.scroll == nil {
		st.scroll = ui.NewScrollState()
	}
	st.open = true
	a.loadChatChanges(true)
	a.bump()
}

func (a *App) closeChatChangesPanel() {
	if !a.chatChanges.open {
		return
	}
	a.chatChanges.open = false
	a.bump()
}

func (a *App) toggleChatChangeFile(path string) {
	st := &a.chatChanges
	if st.patchPath == path {
		a.resetChatChangesPatch()
		a.bump()
		return
	}
	st.patchRev++
	st.patchPath = path
	st.patch = ""
	st.patchErr = ""
	st.patchLoaded = false
	st.patchBusy = true
	rev := st.patchRev
	key, cwd := st.key, st.cwd
	session, _ := a.session()
	a.bump()
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		patch, err := a.readChatChangesPatch(ctx, session, path)
		a.updateQuiet(func() {
			cur := &a.chatChanges
			if cur.patchRev != rev || cur.key != key || cur.cwd != cwd || cur.patchPath != path {
				return
			}
			cur.patchBusy = false
			cur.patchLoaded = true
			cur.patchVersion++
			if err != nil {
				cur.patchErr = err.Error()
				cur.patch = ""
			} else {
				cur.patchErr = ""
				cur.patch = patch
			}
			a.bump()
		})
	}()
}

func (a *App) chatChangesPanelKey() string {
	a.rev.Get()
	st := &a.chatChanges
	if !st.open || !a.chatChangesEnabled() || a.screen.Peek() != ScreenChat {
		return ""
	}
	s, ok := a.session()
	if !ok || s.TerminalOnly || st.key != s.Key() || st.cwd != s.Cwd {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s|%t|%t|%t|%s|%t|%s|%s|%t|%t|%t|%d|%t|%s|",
		st.key.Source, st.key.ID, st.cwd, st.loading, st.loaded, st.git, st.mode,
		st.truncated, st.err, st.patchPath, st.patchBusy, st.patchLoaded, st.patchErr != "",
		st.patchVersion, a.phone(), st.branch)
	for _, f := range st.files {
		fmt.Fprintf(&b, "%s|%s|%d|%d|", f.Path, f.Status, f.Additions, f.Deletions)
	}
	return b.String()
}

func (a *App) chatChangesView() {
	ui.DynamicOn(func() string {
		return a.chatChangesPanelKey()
	}, func(key string) {
		if key == "" {
			return
		}
		a.chatChangesPanel()
	})
}

func (a *App) chatChangesPanel() {
	w, h := windowSize()
	if w <= 0 || h <= 0 {
		return
	}
	closePanel := func() {
		if a.chatChanges.open {
			a.chatChanges.open = false
			a.bump()
		}
	}
	ui.Overlay(func() {
		var back, panel ui.Element
		hasPanel := false
		if a.phone() {
			back = a.overlayBack()
			back.Children(func() {
				hasPanel = true
				panelH := min(float32(760), max(float32(360), h-2*Space8))
				panel = a.overlaySurface(ui.Column().Style(
					s.Width(w), s.Height(panelH), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel),
				)).Role(ui.RoleDialog).Label(S("changes.title"))
				panel.Children(func() { a.chatChangesPanelBody() })
			})
		} else {
			back = ui.Column().Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Align(s.End), s.Justify(s.Center), s.Padding(Space12),
			)
			back.Modal()
			back.Children(func() {
				hasPanel = true
				scrim := s.RGBA(0, 0, 0, .28)
				if a.pal.isLight() {
					scrim = s.RGBA(255, 255, 255, .18)
				}
				ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0), s.Background(scrim)).IgnoreInput(true)
				panelW := min(float32(620), max(float32(360), w-2*Space24))
				panelH := max(float32(260), h-2*Space12)
				panel = ui.Column().Style(
					s.Width(panelW), s.Height(panelH), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel),
					s.Overflow(s.Clip),
				)
				panel = a.floatingSurface(panel, a.pal.tasksDrawerGlass()).Role(ui.RoleDialog).Label(S("changes.title"))
				panel.Children(func() { a.chatChangesPanelBody() })
			})
		}
		back.OverlayShortcut(0, ui.KeyEscape, closePanel)
		if hasPanel {
			panel.OnPressOutside(closePanel)
		}
	})
}

func (a *App) chatChangesPanelBody() {
	st := &a.chatChanges
	a.chatChangesPanelHeader()
	if st.err != "" {
		ui.Text(S("tasks.error")+": "+st.err).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
		if len(st.files) == 0 {
			return
		}
	}
	switch {
	case !st.loaded && st.loading:
		ui.Text(S("changes.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		return
	case st.loaded && !st.git:
		ui.Text(S("tasks.changes.noGit")).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(3))
		return
	case st.loaded && len(st.files) == 0:
		ui.Text(S("tasks.changes.noChanges")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		return
	}
	if st.scroll == nil {
		st.scroll = ui.NewScrollState()
	}
	ui.ScrollView().Key("chat-changes").TrackScroll(st.scroll).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
			for _, f := range st.files {
				a.chatChangeRow(f)
			}
			if st.truncated {
				ui.Text(S("tasks.changes.truncated")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
			}
		})
	})
}

func (a *App) chatChangesPanelHeader() {
	st := &a.chatChanges
	title := func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			ui.Text(S("changes.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(a.chatChangesSummary()).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.SingleLine(true), s.Ellipsis("…"))
		})
	}
	modeRow := func() {
		ui.Row().Style(s.Gap(Space4), s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()), s.NoShrink(true)).Children(func() {
			a.diffModeButton("unified", S("tasks.diff.unified"), st.mode != "split", func() { a.setChatChangesMode("unified") })
			a.diffModeButton("split-right", S("tasks.diff.split"), st.mode == "split", func() { a.setChatChangesMode("split") })
		})
	}
	if a.phone() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Icon(icon("file")).Style(s.Width(Space16), s.Height(Space16), s.TextColor(a.pal.Text2), s.NoShrink(true))
			title()
			bareIconSquare("refresh", S("changes.refresh"), a.actionSize()).OnClick(func() { a.loadChatChanges(true) })
			bareIconSquare("close", S("changes.close"), a.actionSize()).OnClick(func() { a.closeChatChangesPanel() })
		})
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Spacer()
			modeRow()
		})
		return
	}
	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Icon(icon("file")).Style(s.Width(Space16), s.Height(Space16), s.TextColor(a.pal.Text2), s.NoShrink(true))
		title()
		modeRow()
		bareIconSquare("refresh", S("changes.refresh"), a.actionSize()).OnClick(func() { a.loadChatChanges(true) })
		bareIconSquare("close", S("changes.close"), a.actionSize()).OnClick(func() { a.closeChatChangesPanel() })
	})
}

func (a *App) setChatChangesMode(mode string) {
	if a.chatChanges.mode == mode {
		return
	}
	a.chatChanges.mode = mode
	a.bump()
}

func (a *App) chatChangeRow(f tasks.ChangeFile) {
	expanded := a.chatChanges.patchPath == f.Path
	bg := a.pal.Elevated
	if expanded {
		bg = a.pal.Selected
	}
	row := ui.Box().Key("chat-change-"+f.Path).Style(
		s.Width(s.Fill), s.Padding(Space8, Space12), s.Radius(RadiusControl),
		s.Background(bg), s.MinHeight(a.actionSize()),
		s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition()),
	)
	row.Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			chevron := "chevron-right"
			if expanded {
				chevron = "chevron-down"
			}
			ui.Icon(icon(chevron)).Style(s.Width(Space12), s.Height(Space12), s.TextColor(a.pal.Text2), s.NoShrink(true))
			a.taskFileBadge(f.Status)
			ui.Text(f.Path).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(fmt.Sprintf("+%d", f.Additions)).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Done), s.NoShrink(true))
			ui.Text(fmt.Sprintf("−%d", f.Deletions)).Style(s.Font(MonoCode), s.FontSize(11), s.TextColor(a.pal.Danger), s.NoShrink(true))
		})
	})
	row.OnClick(func() { a.toggleChatChangeFile(f.Path) })
	if !expanded {
		return
	}
	st := &a.chatChanges
	if st.patchErr != "" {
		ui.Text(S("tasks.error")+": "+st.patchErr).Style(s.FontSize(12), s.TextColor(a.pal.Danger), s.MaxLines(3))
	}
	switch {
	case st.patchBusy && !st.patchLoaded:
		ui.Text(S("tasks.loading")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
	case st.patchLoaded && st.patch == "":
		ui.Text(S("tasks.changes.noPatch")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
	case st.patchLoaded:
		a.diffViewBox("chat-patch", f.Path, st.patch, st.mode, func(mode string) { a.setChatChangesMode(mode) }, false)
	}
}
