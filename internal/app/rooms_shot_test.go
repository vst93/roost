//go:build shot

package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"image/png"
	"os"
	"testing"
	"time"
)

func TestRoomsShot(t *testing.T) {
	dir := os.Getenv("ROOST_SHOT_DIR")
	if dir == "" {
		t.Skip("ROOST_SHOT_DIR not set")
	}
	room := aRoom("demo")
	room.Name = "roost项目迭代"
	fixture := roomsFixture{rooms: []core. // TestRoomsShot renders the sidebar with a room section and writes the frames
		// out, so the layout can be looked at rather than inferred.
		//
		//	ROOST_SHOT_DIR=/tmp/shots go test -tags shot ./internal/app -run RoomsShot
		//
		// It is behind a tag because it is a renderer, not a check: it asserts nothing,
		// and a test that always passes is a test that will rot.
		// Filtered: the room section must survive a filter that hides every
		// conversation, because the panel has no condition a room can satisfy.
		Room{room}, transcript: []core.Event{{ID: "e1", Kind: core.EventMessage, Role: core.RoleUser, Text: "有人吗", At: time.Unix(10, 0)}, {ID: "e2", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "pm", Text: "在。@pm 已就位，刚把 roost 仓库过了一遍。", At: time.Unix(11, 0)}, {ID: "e3", Kind: core.EventMessage, Role: core.RoleUser, Text: "继续", At: time.Unix(12, 0)}, {ID: "e4", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "dev", Text: "群聊段接上了，`groups.log` 直接进正文。", At: time.Unix(13, 0)}}}
	a := roomsTestApp(t, fixture)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	save := func(name string) {
		f, err := os.Create(dir + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
	save("rooms-list.png")
	a.open(room.Key())
	waitForApp(t, a, func() bool {
		return len(a.transcript.Get()) == 4
	})
	tt.Frame()
	tt.Frame()
	save("rooms-open.png")
	a.sidebarNav.query = "zzz-no-such-session"
	tt.Frame()
	save("rooms-filtered.png")
}
