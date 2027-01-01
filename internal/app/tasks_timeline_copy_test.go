package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

// timelineTextRect finds the lowest shown text node containing marker.
func timelineTextRect(t *testing.T, tt *ui.Tester, marker string) ui.Rect {
	t.Helper()
	var rect ui.Rect
	for _, info := range tt.AccessAll() {
		if strings.Contains(info.Name, marker) && info.Bounds.W > 0 && info.Bounds.H > 0 {
			if rect.W == 0 || info.Bounds.Y > rect.Y {
				rect = info.Bounds
			}
		}
	}
	if rect.W == 0 {
		t.Fatalf("no timeline text containing %q: %v", marker, tt.Texts())
	}
	return rect
}

// On a phone, holding a timeline entry selects the word under the finger with
// the system edit menu, dragging extends the selection with the magnifier,
// and the menu's copy takes the selection.
func TestPhoneTimelineLongPressSelectsAndCopies(t *testing.T) {
	cases := []struct {
		name   string
		kind   string
		event  tasks.Event
		marker string
	}{
		{
			name: "created description",
			kind: "task.created",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.created", Payload: map[string]any{
				"title": "时间线", "state": "backlog",
				"body": "任务描述开头 " + strings.Repeat("描述内容。", 60) + " tail-description",
			}},
			marker: "任务描述开头",
		},
		{
			name: "user comment",
			kind: "task.comment",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.comment", Payload: map[string]any{
				"text": "用户描述 " + strings.Repeat("评论内容。", 40) + " tail-comment",
			}},
			marker: "用户描述",
		},
		{
			name: "bot reply",
			kind: "task.agent.reply",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.agent.reply", Payload: map[string]any{
				"text": "**Bold** 输出 " + strings.Repeat("回复内容。", 60) + " tail-reply",
			}},
			marker: "Bold 输出",
		},
		{
			name: "run error",
			kind: "run.agent_error",
			event: tasks.Event{TS: time.Now(), TaskID: "t1", Kind: "run.agent_error", Payload: map[string]any{
				"error": "verify failed: " + strings.Repeat("报错内容。", 60) + " tail-error",
			}},
			marker: "verify failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, []tasks.Event{tc.event})
			a.platform = "ios"
			tt := ui.NewTester(a.View, 390, 844)
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleButton, S("action.copyText")); ok {
				t.Fatalf("copy button is shown before a long press: %v", tt.Texts())
			}
			rect := timelineTextRect(t, tt, tc.marker)
			p := rect.Center()
			tt.FingerDown(p)
			tt.Advance(600 * time.Millisecond)
			tt.Frame()
			menu, _ := tt.EditMenu()
			if !slices.Contains(menu, "copy") {
				t.Fatalf("holding selected nothing to copy; edit menu = %v", menu)
			}
			if !tt.Command("copy") {
				t.Fatal("copy command was not taken")
			}
			word := tt.Clipboard()
			if word == "" {
				t.Fatal("copying the held word put nothing on the clipboard")
			}
			// Dragging on while held extends the selection and shows the
			// system magnifier.
			tt.SetClipboard("")
			drag := ui.Point{X: min(p.X+80, rect.X+rect.W-4), Y: p.Y}
			tt.FingerMove(drag)
			tt.Frame()
			if _, ok := tt.Magnifier(); !ok {
				t.Error("no magnifier while dragging the selection")
			}
			tt.FingerUp(drag)
			tt.Frame()
			menu, _ = tt.EditMenu()
			if !slices.Contains(menu, "copy") {
				t.Fatalf("edit menu missing after lifting: %v", menu)
			}
			if !tt.Command("copy") {
				t.Fatal("copy command was not taken after dragging")
			}
			if got := tt.Clipboard(); got == "" || !strings.Contains(got, word) {
				t.Fatalf("dragged copy = %q, want it to contain the held word %q", got, word)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, S("action.copyText")); ok {
				t.Fatal("a custom copy button still shows on the phone timeline")
			}
		})
	}
}

// On a phone the detail page's text shares one selection: holding the title
// shows the system edit menu, and the selection handles drag its ends across
// the page.
func TestPhoneTaskDetailSelectionHandlesDrag(t *testing.T) {
	ev := tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.agent.reply", Payload: map[string]any{
		"text": "**Bold** reply body text here",
	}}
	a := detailTestApp(t, tasks.StateReview, []tasks.Run{{ID: "r1", TaskID: "t1", State: tasks.RunDone}}, []tasks.Event{ev})
	a.platform = "ios"
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	var title ui.Rect
	for _, n := range tt.AccessAll() {
		if n.Name == "Fix the space switcher" && n.Bounds.W > title.W {
			title = n.Bounds
		}
	}
	if title.W <= 0 {
		t.Fatalf("no detail title to select: %v", tt.Texts())
	}
	p := title.Center()
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Fatalf("holding the title shows edit menu %v, want copy", menu)
	}
	tt.FingerUp(p)
	tt.Frame()
	if !tt.Command("selectAll") {
		t.Fatal("selectAll was not taken on the phone detail")
	}
	tt.SetClipboard("")
	if !tt.Command("copy") {
		t.Fatal("copy was not taken on the phone detail")
	}
	all := tt.Clipboard()
	if !strings.Contains(all, "Fix the space switcher") || !strings.Contains(all, "Bold reply body text here") {
		t.Fatalf("select all copied %q", all)
	}
	// The start handle sits at the title's first line: dragging it right
	// moves the selection's start into the title.
	from := ui.Point{X: title.X + 2, Y: title.Y + title.H/2}
	tt.FingerDown(from)
	to := ui.Point{X: title.X + 90, Y: title.Y + title.H/2}
	tt.FingerMove(to)
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier while dragging the selection handle")
	}
	tt.FingerUp(to)
	tt.Frame()
	tt.SetClipboard("")
	if !tt.Command("copy") {
		t.Fatal("copy after dragging the handle was not taken")
	}
	if got := tt.Clipboard(); got == all || !strings.Contains(got, "reply body text here") || strings.Contains(got, "Fix the space switcher") {
		t.Fatalf("dragging the start handle copied %q, want the selection moved past the title's start", got)
	}
}
