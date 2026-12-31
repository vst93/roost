package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/tasks"
)

func longPressTimelineText(t *testing.T, tt *ui.Tester, contains string) {
	t.Helper()
	var rect ui.Rect
	for _, info := range tt.AccessAll() {
		if strings.Contains(info.Name, contains) && info.Bounds.W > 0 && info.Bounds.H > 0 {
			if rect.W == 0 || info.Bounds.Y > rect.Y {
				rect = info.Bounds
			}
		}
	}
	if rect.W == 0 {
		t.Fatalf("no timeline text containing %q: %v", contains, tt.Texts())
	}
	p := rect.Center()
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
}

func TestPhoneTimelineLongPressShowsCopyButton(t *testing.T) {
	cases := []struct {
		name   string
		kind   string
		event  tasks.Event
		body   string
		marker string
	}{
		{
			name: "created description",
			kind: "task.created",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.created", Payload: map[string]any{
				"title": "时间线", "state": "backlog",
				"body": "任务描述开头 " + strings.Repeat("描述内容。", 60) + " tail-description",
			}},
			body:   "任务描述开头 " + strings.Repeat("描述内容。", 60) + " tail-description",
			marker: "任务描述开头",
		},
		{
			name: "user comment",
			kind: "task.comment",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.comment", Payload: map[string]any{
				"text": "用户描述 " + strings.Repeat("评论内容。", 40) + " tail-comment",
			}},
			body:   "用户描述 " + strings.Repeat("评论内容。", 40) + " tail-comment",
			marker: "用户描述",
		},
		{
			name: "bot reply",
			kind: "task.agent.reply",
			event: tasks.Event{Seq: 1, TS: time.Now(), TaskID: "t1", Kind: "task.agent.reply", Payload: map[string]any{
				"text": "**Bold** 输出 " + strings.Repeat("回复内容。", 60) + " tail-reply",
			}},
			body:   "**Bold** 输出 " + strings.Repeat("回复内容。", 60) + " tail-reply",
			marker: "Bold 输出",
		},
		{
			name: "run error",
			kind: "run.agent_error",
			event: tasks.Event{TS: time.Now(), TaskID: "t1", Kind: "run.agent_error", Payload: map[string]any{
				"error": "verify failed: " + strings.Repeat("报错内容。", 60) + " tail-error",
			}},
			body:   "verify failed: " + strings.Repeat("报错内容。", 60) + " tail-error",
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
			longPressTimelineText(t, tt, tc.marker)
			btn, ok := tt.AccessByRole(ui.RoleButton, S("action.copyText"))
			if !ok {
				t.Fatalf("long press did not show the copy button: %v", tt.Texts())
			}
			if btn.Bounds.W <= 0 || btn.Bounds.H <= 0 {
				t.Fatalf("copy button has no size: %+v", btn.Bounds)
			}
			if err := tt.Click(S("action.copyText")); err != nil {
				t.Fatalf("click copy: %v", err)
			}
			tt.Frame()
			if got := tt.Clipboard(); got != tc.body {
				t.Fatalf("copied text = %q, want the whole block %q", got, tc.body)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, S("action.copyText")); ok {
				t.Fatal("copy button stayed after copying")
			}
		})
	}
}
