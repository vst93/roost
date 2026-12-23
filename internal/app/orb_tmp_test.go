package app

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func saveOrbCrop(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	b, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
	if !ok {
		b, ok = tt.AccessByRole(ui.RoleButton, S("composer.stop"))
	}
	if !ok {
		t.Fatalf("%s: no action", name)
	}
	img := tt.Image()
	x, y, w, h := int(b.Bounds.X)-4, int(b.Bounds.Y)-4, int(b.Bounds.W)+8, int(b.Bounds.H)+8
	crop := image.NewRGBA(image.Rect(0, 0, w, h))
	for yy := 0; yy < h; yy++ {
		for xx := 0; xx < w; xx++ {
			crop.Set(xx, yy, img.At(x+xx, y+yy))
		}
	}
	f, err := os.Create("/tmp/orbdark-" + name + ".png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, crop); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s bounds=%+v", name, b.Bounds)
}

func TestOrbTmp(t *testing.T) {
	a := newTest(t)
	t.Cleanup(a.client.Close)
	waitSessions(t, a)
	var key core.SessionKey
	for _, s := range a.client.Sessions() {
		if s.Status != core.StatusWorking && s.Pending == 0 {
			key = s.Key()
			break
		}
	}
	a.open(key)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	saveOrbCrop(t, tt, "disabled")
	tt.Click(S("composer.label"))
	tt.Type("x")
	tt.Frame()
	saveOrbCrop(t, tt, "send")
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	saveOrbCrop(t, tt, "send2")
	s, _ := a.client.Session(key)
	s.Status = core.StatusWorking
	a.client.Apply(core.Notice{Source: key.Source, Session: key.ID, SessionInfo: &s, Status: s.Status})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	saveOrbCrop(t, tt, "stop")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	saveOrbCrop(t, tt, "stop-still")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	saveOrbCrop(t, tt, "stop-still2")
}
