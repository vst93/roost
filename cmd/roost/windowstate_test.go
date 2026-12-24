package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

func TestWindowStateStorePersistsAndNormalizes(t *testing.T) {
	dir := t.TempDir()
	states := newWindowStateStore(dir)
	if err := states.SaveWindowStates(map[string]mygo.WindowState{
		mainWindowStateKey: {X: 100, Y: 80, Width: 900, Height: 600, Maximized: true},
		"tiny":             {X: 10, Y: 10, Width: 40, Height: 30},
		"empty":            {X: 10, Y: 10},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, windowStateFile))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]mygo.WindowState
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved["empty"]; ok {
		t.Fatal("invalid empty state was saved")
	}
	if got := saved["tiny"]; got.Width != windowMinWidth || got.Height != windowMinHeight {
		t.Fatalf("tiny state = %+v, want at least the minimum size", got)
	}
	reloaded := newWindowStateStore(dir)
	loaded, err := reloaded.LoadWindowStates()
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded[mainWindowStateKey]; got.X != 100 || got.Y != 80 || got.Width != 900 || got.Height != 600 || !got.Maximized {
		t.Fatalf("reloaded state = %+v", got)
	}
}

func TestWindowStateCaptureKeepsNormalBoundsWhileMaximized(t *testing.T) {
	normal := mygo.WindowState{X: 40, Y: 60, Width: 1000, Height: 700}
	next, ok := nextWindowState(normal, windowCapture{
		bounds:    mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080},
		maximized: true,
	})
	if !ok || !next.Maximized || next.X != 40 || next.Y != 60 || next.Width != 1000 || next.Height != 700 {
		t.Fatalf("maximized capture = %+v ok=%v, want normal bounds kept", next, ok)
	}
	restored, ok := nextWindowState(next, windowCapture{
		bounds: mygo.Rectangle{X: 120, Y: 90, Width: 880, Height: 620},
	})
	if !ok || restored.Maximized || restored.X != 120 || restored.Y != 90 || restored.Width != 880 || restored.Height != 620 {
		t.Fatalf("normal capture = %+v ok=%v", restored, ok)
	}
	full, ok := nextWindowState(restored, windowCapture{
		bounds:     mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080},
		fullScreen: true,
	})
	if !ok || !full.FullScreen || full.Width != 880 || full.Height != 620 {
		t.Fatalf("full screen capture = %+v ok=%v", full, ok)
	}
}
