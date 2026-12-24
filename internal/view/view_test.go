package view

import (
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

func sessions() []core.Session {
	now := time.Now()
	return []core.Session{
		{ID: "a", Source: "s", Title: "Blocked one", Status: core.StatusBlocked, Updated: now.Add(-time.Minute), Pending: 1},
		{ID: "b", Source: "s", Title: "Working one", Status: core.StatusWorking, Updated: now.Add(-2 * time.Minute)},
		{ID: "c", Source: "s", Title: "Old", Status: core.StatusDone, Updated: now.Add(-2 * time.Hour)},
		{ID: "d", Source: "s", Title: "Newer done", Status: core.StatusDone, Updated: now.Add(-5 * time.Minute)},
		{ID: "e", Source: "s", Title: "", Status: core.StatusUnknown, Updated: now.Add(-3 * time.Hour)},
	}
}

func TestSidebarPutsNeedsYouFirst(t *testing.T) {
	groups := Sidebar(sessions(), nil)
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3", len(groups))
	}
	if groups[0].Bucket != core.BucketNeedsYou {
		t.Errorf("first section = %v, want needs you", groups[0].Bucket)
	}
	if len(groups[0].Rows) != 1 || groups[0].Rows[0].Session.ID != "a" {
		t.Fatalf("needs-you rows = %+v", groups[0].Rows)
	}
	if groups[1].Bucket != core.BucketWorking || len(groups[1].Rows) != 1 {
		t.Errorf("working = %+v", groups[1])
	}
	// The quiet section holds done, idle and unknown, newest first: a session
	// that just finished must not be buried under an old one.
	got := []string{}
	for _, r := range groups[2].Rows {
		got = append(got, r.Session.ID)
	}
	want := []string{"d", "c", "e"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("done order = %v, want %v", got, want)
		}
	}
}

func TestSidebarSkipsEmptyGroups(t *testing.T) {
	only := []core.Session{{ID: "x", Source: "s", Status: core.StatusDone, Updated: time.Now()}}
	groups := Sidebar(only, nil)
	if len(groups) != 3 {
		t.Fatalf("groups = %d", len(groups))
	}
	if len(groups[0].Rows)+len(groups[1].Rows) != 0 {
		t.Errorf("empty sections have rows: %+v %+v", groups[0].Rows, groups[1].Rows)
	}
}

func TestLocalStateIsPerSource(t *testing.T) {
	src := core.SourceID("a")
	other := core.SourceID("b")
	state := func(k core.SessionKey) LocalState {
		if k.Source == src {
			return LocalState{Draft: "half typed"}
		}
		return LocalState{}
	}
	same := []core.Session{
		{ID: "same", Source: src, Status: core.StatusDone, Updated: time.Now()},
		{ID: "same", Source: other, Status: core.StatusDone, Updated: time.Now()},
	}
	groups := Sidebar(same, state)
	rows := groups[2].Rows
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	var withDraft int
	for _, r := range rows {
		if r.Draft {
			withDraft++
			if r.Session.Source != src {
				t.Errorf("draft shown on %v", r.Session.Source)
			}
		}
	}
	if withDraft != 1 {
		t.Errorf("drafts shown = %d, want 1: a draft must never appear on another source's session", withDraft)
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "now"},
		{now.Add(-5 * time.Minute), "5m"},
		{now.Add(-3 * time.Hour), "3h"},
		{now.Add(-2 * 24 * time.Hour), "2d"},
		{now.Add(-40 * 24 * time.Hour), now.Add(-40 * 24 * time.Hour).Local().Format("Jan 2")},
	}
	for _, c := range cases {
		if got := Ago(c.at, now); got != c.want {
			t.Errorf("Ago(%v) = %q, want %q", c.at, got, c.want)
		}
	}
	t.Run("local date and clock", func(t *testing.T) {
		original := time.Local
		t.Cleanup(func() { time.Local = original })
		for _, c := range []struct {
			offset          int
			at, date, clock string
		}{
			{8, "2026-01-02T22:30:00+03:00", "Jan 3", "01-03 03:30"},
			{-8, "2026-01-02T05:30:00Z", "Jan 1", "01-01 21:30"},
		} {
			time.Local = time.FixedZone("Desktop", c.offset*60*60)
			at, err := time.Parse(time.RFC3339, c.at)
			if err != nil {
				t.Fatal(err)
			}
			if date := Ago(at, at.AddDate(0, 0, 8)); date != c.date {
				t.Errorf("date for %s at UTC%+d is %q, want %q", c.at, c.offset, date, c.date)
			}
			// The clock is read as of that same moment, so the year is the
			// event's own and is left off.
			if clock := ClockAt(at, at); clock != c.clock {
				t.Errorf("clock for %s at UTC%+d is %q, want %q", c.at, c.offset, clock, c.clock)
			}
		}
	})
	t.Run("every event carries its date", func(t *testing.T) {
		now := time.Date(2026, 3, 14, 9, 0, 0, 0, time.Local)
		for _, c := range []struct {
			name string
			at   time.Time
			want string
		}{
			{"earlier today", now.Add(-3 * time.Hour), "03-14 06:00"},
			{"yesterday", now.AddDate(0, 0, -1), "03-13 09:00"},
			{"earlier this year", time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local), "01-02 15:04"},
			{"another year", time.Date(2024, 12, 31, 23, 59, 0, 0, time.Local), "2024-12-31 23:59"},
		} {
			if got := ClockAt(c.at, now); got != c.want {
				t.Errorf("%s: clock = %q, want %q", c.name, got, c.want)
			}
		}
	})
}

func TestTitleFallsBack(t *testing.T) {
	if got := Title(core.Session{Title: "   "}); got != i18n.S("session.untitled") {
		t.Errorf("empty title = %q", got)
	}
	long := Title(core.Session{Title: "a very long title that should be cut somewhere sensible for the sidebar width indeed yes"})
	if len([]rune(long)) > 66 {
		t.Errorf("title not trimmed: %d runes", len([]rune(long)))
	}
}

func TestCapSummaryNamesWhatIsMissing(t *testing.T) {
	got := CapSummary(core.CapList | core.CapRead)
	if got == "" {
		t.Fatal("empty summary")
	}
	// A read-only connection must say so rather than leave it to be found.
	if !contains(got, i18n.S("cap.missing")) {
		t.Errorf("summary hides the missing parts: %q", got)
	}
}

func TestToolLine(t *testing.T) {
	e := core.Event{Kind: core.EventTool, Tool: "Read", Title: "internal/upload/upload_test.go"}
	if got := ToolLine(e); got != "Read  internal/upload/upload_test.go" {
		t.Errorf("ToolLine = %q", got)
	}
}

func TestToolTargetShortens(t *testing.T) {
	cases := map[string]string{
		"/home/dev/apps/x/internal/upload/upload_test.go": "upload/upload_test.go",
		"main.go":        "main.go",
		"":               "",
		"/tmp/a/b/c.txt": "b/c.txt",
	}
	for in, want := range cases {
		if got := ToolTarget(in); got != want {
			t.Errorf("ToolTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestComposerHintFollowsCapabilities(t *testing.T) {
	if got := ComposerHint(0, false); got != i18n.S("composer.readonly") {
		t.Errorf("read-only hint = %q", got)
	}
	// The placeholder is never the same sentence as the hint below it: they
	// both said "Answer what is waiting first" once, which read as a bug.
	if got := ComposerHint(core.CapSend, true); got != i18n.S("composer.answerFirstPlaceholder") {
		t.Errorf("blocked hint = %q", got)
	}
	if got := ComposerHint(core.CapSend, false); got != i18n.S("composer.placeholder") {
		t.Errorf("normal hint = %q", got)
	}
}

func TestBucketOfNeverGuesses(t *testing.T) {
	if core.BucketOf("") != core.BucketDone {
		t.Error("an unknown status must not push a session into needs-you")
	}
	if core.BucketOf(core.StatusUnknown) != core.BucketDone {
		t.Error("unknown must sit in the quiet section")
	}
}

func contains(hay, needle string) bool {
	for i := 0; i+len(needle) <= len(hay); i++ {
		if hay[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

func TestHeaderTitleCutsAtSeparatorsAndTrims(t *testing.T) {
	if got := HeaderTitle("Review the build", 20); got != "Review the build" {
		t.Errorf("short title changed to %q", got)
	}
	if got := HeaderTitle("workspace/feature/checkout", 20); got != "checkout" {
		t.Errorf("slash title = %q, want its last segment", got)
	}
	if got := HeaderTitle("~/work/roost/internal/app/very-long-file-name.go", 20); len([]rune(got)) > 20 || !contains(got, "very-long") {
		t.Errorf("long path title = %q, want the tail trimmed within 20 runes", got)
	}
	if got := HeaderTitle("Claude — Fix the flaky upload test that fails on CI", 20); !contains(got, "Fix the flaky") || len([]rune(got)) > 20 {
		t.Errorf("dash title = %q, want the task part within 20 runes", got)
	}
	if got := HeaderTitle("Fix the flaky upload test", 12); len([]rune(got)) > 12 || !contains(got, "…") {
		t.Errorf("plain long title = %q, want trimmed within 12 runes", got)
	}
}
