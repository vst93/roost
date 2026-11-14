package main

// The sidebar's grouping (M3-H5 §3): what waits on a human, then what works,
// then what finished, then everything else — with the group's title in 11px
// tertiary, and no header for a group with nothing in it.

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/asuka/ops"
	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/proto"
)

// sidebarTexts is the screen's texts, narrowed to the ones a grouping test
// cares about: group titles and session titles, in the order they are drawn.
func sidebarTexts(a *uitest.App, want ...string) []string {
	var out []string
	for _, text := range a.Texts() {
		if slices.Contains(want, text) {
			out = append(out, text)
		}
	}
	return out
}

func statusSession(id string, status proto.Status, at time.Time) proto.Session {
	return proto.Session{ID: id, Agent: "herdr", Title: id, Status: status, UpdatedAt: &at}
}

// TestAppSidebarGroupOrder: one session per status → the four groups in their
// order, each session under its own, and Idle/Unknown in one group.
func TestAppSidebarGroupOrder(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	src := fakeSource{sessions: []proto.Session{
		// Deliberately out of group order, and oldest-first within a group.
		statusSession("idle-1", proto.StatusIdle, at),
		statusSession("working-1", proto.StatusWorking, at),
		statusSession("done-1", proto.StatusDone, at),
		statusSession("blocked-1", proto.StatusBlocked, at),
		statusSession("unknown-1", proto.StatusUnknown, at),
	}}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("5 sessions")

	got := sidebarTexts(a, "Needs you", "Working", "Done", "Idle",
		"blocked-1", "working-1", "done-1", "idle-1", "unknown-1")
	want := []string{
		"Needs you", "blocked-1",
		"Working", "working-1",
		"Done", "done-1",
		"Idle", "idle-1", "unknown-1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("sidebar order =\n  %q\nwant\n  %q", got, want)
	}
}

// TestAppSidebarKeepsTheSourceOrderInAGroup: grouping reorders groups, never the
// sessions inside one: the list's own order (most recent activity first) is
// what a group shows.
func TestAppSidebarKeepsTheSourceOrderInAGroup(t *testing.T) {
	now := time.Now()
	src := fakeSource{sessions: []proto.Session{
		statusSession("newest", proto.StatusWorking, now),
		statusSession("middle", proto.StatusWorking, now.Add(-time.Hour)),
		statusSession("oldest", proto.StatusWorking, now.Add(-2*time.Hour)),
	}}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("3 sessions")

	got := sidebarTexts(a, "Working", "newest", "middle", "oldest")
	want := []string{"Working", "newest", "middle", "oldest"}
	if !slices.Equal(got, want) {
		t.Errorf("within-group order = %q, want %q", got, want)
	}
}

// TestAppSidebarHidesEmptyGroups: a group with nothing in it has no header —
// nothing to say, and no empty section to scroll past.
func TestAppSidebarHidesEmptyGroups(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	src := fakeSource{sessions: []proto.Session{
		statusSession("done-1", proto.StatusDone, at),
		statusSession("working-1", proto.StatusWorking, at),
	}}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("2 sessions")

	a.Expect("Working", "working-1", "Done", "done-1")
	a.ExpectNo("Needs you", "Idle")
}

// TestAppSidebarHeaderStyle is the header's look: 11px, the tertiary text
// color, on the left, 12 above it and 4 below.
func TestAppSidebarHeaderStyle(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	src := fakeSource{sessions: []proto.Session{
		statusSession("blocked-1", proto.StatusBlocked, at),
	}}
	a := uitest.Mount(t, func() ui.Node { return AppWith(src) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("1 session")

	label := a.Get("Needs you")
	row := label.Parent // the header's view, which is the list's row
	if row == nil {
		t.Fatal("the group header has no row")
	}
	// The fake host measures text at 20 points a line, so the row is 12 + 20 + 4.
	if got := row.Frame[3]; got != 36 {
		t.Errorf("header row height = %v, want 36 (12 above + 20 line + 4 below)", got)
	}
	if got := label.Frame[1]; got != 12 {
		t.Errorf("header text y = %v, want 12", got)
	}
	if got := label.Frame[0]; got != 0 {
		t.Errorf("header text x = %v, want 0 (left aligned)", got)
	}
	if got := label.Float(ops.PropFontSize); got != 11 {
		t.Errorf("header font size = %v, want 11", got)
	}
	if got, want := ui.Color(label.Int(ops.PropColor)), theme.Text3; got != want {
		t.Errorf("header color = %v, want text3 %v", got, want)
	}
}
