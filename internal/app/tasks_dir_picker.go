package app

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// spaceDirPickerOverlay draws the folder picker above the space form: a
// centered dialog on desktop and a bottom sheet on a phone. The outer layer is
// keyed by the open picker itself, so navigating, filtering or refreshing
// updates the contents without replaying the arrival motion or remounting the
// filter field while typing.
func (a *App) spaceDirPickerOverlay() {
	ui.DynamicOn(func() *spaceForm {
		a.rev.Get()
		t := a.tasks
		if t == nil || t.sf == nil || !t.sf.picking {
			return nil
		}
		return t.sf
	}, func(sf *spaceForm) {
		if sf == nil {
			return
		}
		a.spaceDirPickerDialog(sf)
	})
}

// spaceDirPickerDialog sizes and mounts the picker panel. The dialog covers
// the form's own dialog on desktop; on a phone it rises as a sheet from the
// bottom edge with the shared grabber and large touch rows.
func (a *App) spaceDirPickerDialog(sf *spaceForm) {
	w, h := windowSize()
	if w <= 0 || h <= 0 {
		return
	}
	width := min(float32(600), w-64)
	height := min(float32(620), h-80)
	if a.phone() {
		width = w
		height = min(float32(680), h-48)
	}
	if sf.pickFilterSig == nil {
		sf.pickFilterSig = ui.NewSignal("")
	}
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			panel = a.overlaySurface(ui.Column().Style(
				s.Width(width), s.Height(height), s.Padding(Space16), s.Gap(Space12),
				s.Radius(RadiusPanel),
			).Role(ui.RoleDialog).Label(S("tasks.space.pickTitle"))).Children(func() {
				a.spaceDirPickerBody(sf)
			})
		})
		close := func() { a.closeDirPicker() }
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}

func (a *App) spaceDirPickerBody(sf *spaceForm) {
	phone := a.phone()
	// Header: folder mark, title and subtitle on the left, close on the right.
	ui.Row().Style(s.Gap(Space12), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(
			s.Width(34), s.Height(34), s.Radius(RadiusControl), s.NoShrink(true),
			s.Background(a.pal.AccentTint), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Icon(icon("folder")).Style(s.Width(17), s.Height(17), s.TextColor(a.pal.AccentText))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(0)).Children(func() {
			ui.Text(S("tasks.space.pickTitle")).Style(
				s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text),
				s.SingleLine(true), s.Ellipsis("…"),
			)
			ui.Text(S("tasks.space.pickSubtitle")).Style(
				s.FontSize(11), s.TextColor(a.pal.Text3), s.SingleLine(true), s.Ellipsis("…"),
			)
		})
		close := a.glassIconSquare("close", S("tasks.close"), a.actionSize())
		close.OnClick(func() { a.closeDirPicker() })
	})

	// Path controls and clickable breadcrumbs update with navigation.
	ui.DynamicOn(func() string {
		a.rev.Get()
		return spaceDirPathKey(sf)
	}, func(string) {
		a.spaceDirPickerPath(sf)
	})

	// Filter field stays mounted while the list below updates.
	if sf.pickFilterSig == nil {
		sf.pickFilterSig = ui.NewSignal("")
	}
	searchRow := ui.Row().Key("space-dir-filter").Style(s.Width(s.Fill), s.NoShrink(true))
	a.panelSearch(searchRow, sf.pickFilterSig, S("tasks.space.pickFilter"), S("tasks.space.pickFilter"))

	// Folder list: loading, error, empty and rows all live here.
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.DynamicOn(func() string {
			a.rev.Get()
			q := ""
			if sf.pickFilterSig != nil {
				q = sf.pickFilterSig.Get()
			}
			return spaceDirListKey(sf, q)
		}, func(string) {
			a.spaceDirPickerList(sf)
		})
	})

	// Footer: the current path on desktop, then Cancel and the primary action.
	footer := []s.Attr{s.Gap(Space8), s.Align(s.Center), s.Width(s.Fill)}
	if phone {
		footer = append(footer, s.Wrap(true))
	} else {
		footer = append(footer, s.Justify(s.End))
	}
	ui.Row().Style(footer...).Children(func() {
		if !phone {
			ui.Text(func() string {
				a.rev.Get()
				return sf.listDir
			}).Style(
				s.Grow(1), s.MinWidth(0), s.Font(MonoCode), s.FontSize(11),
				s.TextColor(a.pal.Text3), s.SingleLine(true), s.Ellipsis("…"),
			)
		}
		cancel := a.button(S("tasks.cancel"))
		here := a.primaryButton(S("tasks.space.pickHere")).Disabled(func() bool {
			a.rev.Get()
			return sf.listBusy || sf.listErr != "" || sf.listing == nil
		})
		if phone {
			cancel = cancel.Style(s.Grow(1), s.MinWidth(0))
			here = here.Style(s.Grow(1), s.MinWidth(0))
		}
		cancel.OnClick(func() { a.closeDirPicker() })
		here.OnClick(func() {
			if sf.listBusy || sf.listErr != "" || sf.listing == nil {
				return
			}
			a.pickSpaceDir(sf.listing.Dir)
		})
	})
}

func (a *App) spaceDirPickerPath(sf *spaceForm) {
	phone := a.phone()
	dir := sf.listDir
	if dir == "" && sf.listing != nil {
		dir = sf.listing.Dir
	}
	parent := serverDirParent(dir)
	if sf.listing != nil && sf.listing.Dir == dir && sf.listing.Parent != "" {
		parent = sf.listing.Parent
	}
	upLabel := S("tasks.space.pickUp")
	homeLabel := S("tasks.space.pickHome")
	refreshLabel := S("tasks.space.pickRefresh")

	ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Wrap(true), s.Width(s.Fill)).Children(func() {
		if phone {
			up := a.tasksPhonePillButton("arrow-up", upLabel, upLabel, TouchTarget, 12, false)
			up.Disabled(parent == "")
			up.OnClick(func() {
				if parent != "" {
					a.loadSpaceDirs(parent)
				}
			})
			home := a.tasksPhonePillButton("home", homeLabel, homeLabel, TouchTarget, 12, false)
			home.OnClick(func() { a.loadSpaceDirs("") })
			refresh := a.glassIconSquare("refresh", refreshLabel, TouchTarget)
			refresh.Disabled(sf.listBusy)
			refresh.OnClick(func() { a.loadSpaceDirs(sf.listTarget) })
			return
		}
		up := a.glassWordedButton("arrow-up", upLabel, 12).Style(s.MinHeight(a.actionSize()), s.Padding(0, Space12))
		up.Disabled(parent == "")
		up.OnClick(func() {
			if parent != "" {
				a.loadSpaceDirs(parent)
			}
		})
		home := a.glassWordedButton("home", homeLabel, 12).Style(s.MinHeight(a.actionSize()), s.Padding(0, Space12))
		home.OnClick(func() { a.loadSpaceDirs("") })
		refresh := a.glassWordedButton("refresh", refreshLabel, 12).Style(s.MinHeight(a.actionSize()), s.Padding(0, Space12))
		refresh.Disabled(sf.listBusy)
		refresh.OnClick(func() { a.loadSpaceDirs(sf.listTarget) })
	})

	crumbs := dirCrumbs(dir)
	if len(crumbs) == 0 {
		return
	}
	crumbH := a.actionSize()
	ui.Row().Style(
		s.Width(s.Fill), s.Overflow(s.ScrollX), s.Gap(Space4), s.Align(s.Center),
	).Children(func() {
		for i, c := range crumbs {
			if i > 0 {
				ui.Icon(icon("chevron-right")).Style(
					s.Width(10), s.Height(10), s.TextColor(a.pal.Text3), s.NoShrink(true),
				)
			}
			c := c
			current := i == len(crumbs)-1
			label := c.Path
			if label == "/" {
				label = S("tasks.space.pickRoot")
			}
			crumb := ui.ButtonBase().Style(
				s.Height(crumbH), s.MinHeight(crumbH), s.Padding(0, Space8), s.Radius(RadiusPill),
				s.NoShrink(true), s.Hover(s.Background(a.pal.hoverWash())),
				s.Pressed(s.Background(a.pal.pressWash()), s.Scale(.96)),
				ui.Animate(colourTransition()),
			).Label(label)
			crumb.FocusRing(true)
			crumb.OnClick(func() { a.loadSpaceDirs(c.Path) })
			crumb.Children(func() {
				col := a.pal.Text2
				weight := s.Medium
				if current {
					col = a.pal.Text
					weight = s.Bold
				}
				ui.Text(c.Name).Style(
					s.Font(MonoCode), s.FontSize(11), s.FontWeight(weight),
					s.TextColor(col), s.SingleLine(true),
				)
			})
		}
	})
}

func (a *App) spaceDirPickerList(sf *spaceForm) {
	phone := a.phone()
	if sf.listErr != "" {
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(Space12), s.Padding(Space16),
			s.Align(s.Center), s.Justify(s.Center), s.Radius(RadiusCard),
			s.Background(a.pal.foldedSurface()),
		).Children(func() {
			ui.Icon(icon("alert")).Style(s.Width(22), s.Height(22), s.TextColor(a.pal.Blocked))
			ui.Text(S("tasks.space.pickFail")).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(a.pal.Text))
			ui.Text(sf.listErr).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(3))
			retry := a.button(S("action.retry"))
			retry.OnClick(func() { a.loadSpaceDirs(sf.listTarget) })
		})
		return
	}
	if sf.listBusy {
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(Space8),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			if !ui.Untrack(ui.Current().Preferences).ReduceMotion {
				ui.Spinner()
			}
			ui.Text(S("tasks.space.pickLoading")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		})
		return
	}
	if sf.listing == nil {
		ui.Text(S("tasks.space.pickEmpty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3), s.Padding(Space12))
		return
	}
	query := ""
	if sf.pickFilterSig != nil {
		query = strings.TrimSpace(sf.pickFilterSig.Peek())
	}
	entries := filterDirEntries(sf.listing.Entries, query)
	if len(entries) == 0 {
		iconName := "folder"
		msg := S("tasks.space.pickEmpty")
		if len(sf.listing.Entries) > 0 {
			iconName = "search"
			msg = S("tasks.space.pickNoMatch")
		}
		ui.Column().Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(Space8),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(Space16),
		).Children(func() {
			ui.Icon(icon(iconName)).Style(s.Width(22), s.Height(22), s.TextColor(a.pal.Text3))
			ui.Text(msg).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
		})
		return
	}
	rowH := float32(40)
	if phone {
		rowH = 48
	}
	base := sf.listing.Dir
	if base == "" {
		base = sf.listDir
	}
	ui.ScrollView().Key("tasks-dir-list").TrackScroll(a.tasks.dirsScroll).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(Space4),
		s.Radius(RadiusCard), s.Background(a.pal.foldedSurface()),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(Space4)).Children(func() {
			for _, e := range entries {
				e := e
				path := joinServerDir(base, e.Name)
				row := ui.ButtonBase().Style(
					s.Width(s.Fill), s.MinHeight(rowH), s.Padding(Space4, Space12),
					s.Gap(Space12), s.Align(s.Center), s.Justify(s.Start),
					s.Radius(RadiusControl),
					s.Hover(s.Background(a.pal.hoverWash())),
					s.Pressed(s.Background(a.pal.pressWash()), s.Scale(.992)),
					ui.Animate(colourTransition()),
				).Label(e.Name)
				row.FocusRing(true)
				row.Children(func() {
					ui.Icon(icon("folder")).Style(s.Width(16), s.Height(16), s.TextColor(a.pal.Text2), s.NoShrink(true))
					ui.Text(e.Name).Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(FontBodySm), s.TextColor(a.pal.Text),
						s.SingleLine(true), s.Ellipsis("…"),
					)
					if e.IsRepo {
						ui.Row().Style(
							s.Gap(Space4), s.Align(s.Center), s.Padding(Space4, Space8),
							s.Radius(RadiusPill), s.Background(a.pal.tasksCardFill()), s.NoShrink(true),
						).Children(func() {
							ui.Icon(icon("branch")).Style(s.Width(11), s.Height(11), s.TextColor(a.pal.Text3), s.NoShrink(true))
							ui.Text("Git").Style(s.FontSize(10), s.FontWeight(s.Medium), s.TextColor(a.pal.Text3), s.SingleLine(true))
						})
					}
					ui.Icon(icon("chevron-right")).Style(s.Width(14), s.Height(14), s.TextColor(a.pal.Text3), s.NoShrink(true))
				})
				row.OnClick(func() { a.loadSpaceDirs(path) })
			}
		})
	})
}

// spaceDirPathKey covers the path controls and breadcrumbs.
func spaceDirPathKey(sf *spaceForm) string {
	if sf == nil {
		return ""
	}
	dir := sf.listDir
	if dir == "" && sf.listing != nil {
		dir = sf.listing.Dir
	}
	parent := ""
	if sf.listing != nil && sf.listing.Dir == dir {
		parent = sf.listing.Parent
	}
	return fmt.Sprintf("%s|%s|%t|%t", dir, parent, sf.listBusy, sf.listErr != "")
}

// spaceDirListKey covers the picker's content region: loading, error, the
// listing and the filter query. The filter field itself is mounted outside
// this region, so typing never remakes it or drops its input method state.
func spaceDirListKey(sf *spaceForm, query string) string {
	if sf == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%t|%s|%s|%s|%s", sf.listBusy, sf.listErr, sf.listTarget, sf.listDir, strings.ToLower(strings.TrimSpace(query)))
	if sf.listing != nil {
		fmt.Fprintf(&b, "|%s|%s", sf.listing.Dir, sf.listing.Parent)
		for _, e := range sf.listing.Entries {
			fmt.Fprintf(&b, ";%s:%t", e.Name, e.IsRepo)
		}
	}
	return b.String()
}

// dirCrumb is one clickable segment of a server directory path.
type dirCrumb struct {
	Name string
	Path string
}

// dirCrumbs breaks a server path into breadcrumb segments, supporting both
// Unix and Windows separators because the server may run another system than
// this client.
func dirCrumbs(dir string) []dirCrumb {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	sep := "/"
	if strings.Contains(dir, "\\") && !strings.Contains(dir, "/") {
		sep = "\\"
	}
	var crumbs []dirCrumb
	if sep == "/" {
		root := strings.HasPrefix(dir, "/")
		if root {
			crumbs = append(crumbs, dirCrumb{Name: "/", Path: "/"})
		}
		cur := ""
		if root {
			cur = "/"
		}
		for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
			if part == "" {
				continue
			}
			switch {
			case cur == "":
				cur = part
			case cur == "/":
				cur = "/" + part
			default:
				cur = cur + "/" + part
			}
			crumbs = append(crumbs, dirCrumb{Name: part, Path: cur})
		}
		return crumbs
	}
	root := ""
	rest := dir
	if len(dir) >= 2 && dir[1] == ':' {
		root = dir[:2] + "\\"
		rest = strings.TrimPrefix(dir[2:], "\\")
	} else if strings.HasPrefix(dir, "\\\\") {
		parts := strings.SplitN(strings.TrimPrefix(dir, "\\\\"), "\\", 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			root = "\\\\" + parts[0] + "\\" + parts[1] + "\\"
			rest = ""
			if len(parts) == 3 {
				rest = parts[2]
			}
		} else {
			rest = strings.TrimPrefix(dir, "\\\\")
		}
	} else if strings.HasPrefix(dir, "\\") {
		root = "\\"
		rest = strings.TrimPrefix(dir, "\\")
	}
	cur := strings.TrimSuffix(root, "\\")
	if root != "" {
		crumbs = append(crumbs, dirCrumb{Name: root, Path: root})
	}
	for _, part := range strings.Split(rest, "\\") {
		if part == "" {
			continue
		}
		if cur == "" {
			cur = part
		} else {
			cur = cur + "\\" + part
		}
		crumbs = append(crumbs, dirCrumb{Name: part, Path: cur})
	}
	return crumbs
}

// joinServerDir appends a child name using the separator already present in
// the server path.
func joinServerDir(dir, name string) string {
	if dir == "" {
		return name
	}
	sep := "/"
	if strings.Contains(dir, "\\") && !strings.Contains(dir, "/") {
		sep = "\\"
	}
	if strings.HasSuffix(dir, sep) || strings.HasSuffix(dir, "/") || strings.HasSuffix(dir, "\\") {
		return dir + name
	}
	return dir + sep + name
}

// serverDirBase returns the last segment of a server path.
func serverDirBase(dir string) string {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/\\")
	if dir == "" {
		return ""
	}
	if i := strings.LastIndexAny(dir, "/\\"); i >= 0 {
		return dir[i+1:]
	}
	return dir
}

// serverDirParent computes the parent of a server path without assuming this
// client's own filesystem separator.
func serverDirParent(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	sep := "/"
	if strings.Contains(dir, "\\") && !strings.Contains(dir, "/") {
		sep = "\\"
	}
	trimmed := strings.TrimRight(dir, "/\\")
	if trimmed == "" {
		return ""
	}
	if sep == "\\" && len(trimmed) == 2 && trimmed[1] == ':' {
		return ""
	}
	idx := strings.LastIndex(trimmed, sep)
	if idx < 0 {
		return ""
	}
	if idx == 0 {
		return sep
	}
	parent := trimmed[:idx]
	if sep == "\\" && len(parent) == 2 && parent[1] == ':' {
		return parent + sep
	}
	return parent
}

func filterDirEntries(entries []tasks.DirEntry, query string) []tasks.DirEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return entries
	}
	out := make([]tasks.DirEntry, 0, len(entries))
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), q) {
			out = append(out, e)
		}
	}
	return out
}
