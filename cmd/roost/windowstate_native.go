//go:build !js

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Window bounds are kept in the same window-state.json MyGo reads, so an
// existing file keeps working. The app saves the state itself while the window
// is running, debounced after a move or resize, instead of waiting only for a
// clean close: on Linux a crash, a session logout or a package update killing
// the process otherwise left the last remembered frame stale, which read as
// the window never remembering its size or place.
const (
	windowStateFile     = "window-state.json"
	windowStateDebounce = 350 * time.Millisecond
	windowMinWidth      = 520
	windowMinHeight     = 460
	windowDefaultWidth  = 1240
	windowDefaultHeight = 820
)

type windowStateStore struct {
	mu     sync.Mutex
	path   string
	states map[string]mygo.WindowState
	dirty  bool
	timer  *time.Timer
}

func newWindowStateStore(dir string) *windowStateStore {
	s := &windowStateStore{path: filepath.Join(dir, windowStateFile), states: map[string]mygo.WindowState{}}
	data, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		var states map[string]mygo.WindowState
		if err := json.Unmarshal(data, &states); err != nil {
			log.Printf("roost: window state: %v", err)
			break
		}
		for key, state := range states {
			if state, ok := normalizeWindowState(state); ok {
				s.states[key] = state
			}
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		log.Printf("roost: window state: %v", err)
	}
	return s
}

func normalizeWindowState(st mygo.WindowState) (mygo.WindowState, bool) {
	if st.Width <= 0 || st.Height <= 0 {
		return st, false
	}
	if st.Width < windowMinWidth {
		st.Width = windowMinWidth
	}
	if st.Height < windowMinHeight {
		st.Height = windowMinHeight
	}
	return st, true
}

func cloneWindowStates(in map[string]mygo.WindowState) map[string]mygo.WindowState {
	out := make(map[string]mygo.WindowState, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// LoadWindowStates implements mygo.WindowStateStore.
func (s *windowStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneWindowStates(s.states), nil
}

// SaveWindowStates implements mygo.WindowStateStore. MyGo calls it when a
// window closes and when the app quits with its final capture, which is the
// authoritative normal bounds and maximized/full-screen state.
func (s *windowStateStore) SaveWindowStates(states map[string]mygo.WindowState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clean := make(map[string]mygo.WindowState, len(states))
	for key, state := range states {
		if state, ok := normalizeWindowState(state); ok {
			clean[key] = state
		}
	}
	s.states = clean
	s.stopTimerLocked()
	err := s.writeLocked()
	s.dirty = err != nil
	return err
}

func (s *windowStateStore) stopTimerLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *windowStateStore) writeLocked() error {
	data, err := json.MarshalIndent(s.states, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".window-state-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

func (s *windowStateStore) update(key string, st mygo.WindowState) {
	st, ok := normalizeWindowState(st)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev, exists := s.states[key]; exists && prev == st {
		return
	}
	s.states[key] = st
	s.dirty = true
	if s.timer == nil {
		s.timer = time.AfterFunc(windowStateDebounce, s.flush)
	} else {
		s.timer.Reset(windowStateDebounce)
	}
}

func (s *windowStateStore) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.timer = nil
	if !s.dirty {
		return
	}
	if err := s.writeLocked(); err == nil {
		s.dirty = false
	}
}

// Flush writes a pending debounced state now, as the window closes.
func (s *windowStateStore) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimerLocked()
	if !s.dirty {
		return
	}
	if err := s.writeLocked(); err == nil {
		s.dirty = false
	}
}

// capture reads the window's current normal bounds and maximize/full-screen
// state into the store. A maximized, full-screen or minimized window keeps the
// normal bounds last seen, as MyGo's own capture does, so leaving full screen
// or maximizing returns to the size the person had set.
func (s *windowStateStore) capture(key string, win *mygo.Window) {
	if win == nil || win.IsDestroyed() || win.IsMinimized() {
		return
	}
	s.mu.Lock()
	st := s.states[key]
	s.mu.Unlock()
	x, y, w, h, hasPixels := nativePixelBounds(win)
	next, ok := nextWindowState(st, windowCapture{
		bounds:     win.Bounds(),
		maximized:  win.IsMaximized(),
		fullScreen: win.IsFullScreen(),
		pixels:     windowPixels{x: x, y: y, width: w, height: h},
		hasPixels:  hasPixels,
	})
	if !ok {
		return
	}
	s.update(key, next)
}

type windowPixels struct{ x, y, width, height int }

type windowCapture struct {
	bounds     mygo.Rectangle
	maximized  bool
	fullScreen bool
	pixels     windowPixels
	hasPixels  bool
}

// nextWindowState applies a capture to the previous state. A maximized or
// full-screen window keeps the normal bounds last seen, so unmaximizing or
// leaving full screen returns to them, as MyGo's own state capture does.
func nextWindowState(prev mygo.WindowState, c windowCapture) (mygo.WindowState, bool) {
	prev.Maximized, prev.FullScreen = c.maximized, c.fullScreen
	if c.maximized || c.fullScreen {
		if prev.Width <= 0 || prev.Height <= 0 {
			return prev, false
		}
		return prev, true
	}
	if c.bounds.Width <= 0 || c.bounds.Height <= 0 {
		return prev, prev.Width > 0 && prev.Height > 0
	}
	prev.X, prev.Y, prev.Width, prev.Height = c.bounds.X, c.bounds.Y, c.bounds.Width, c.bounds.Height
	if c.hasPixels {
		prev.PixelX, prev.PixelY = c.pixels.x, c.pixels.y
		prev.PixelWidth, prev.PixelHeight = c.pixels.width, c.pixels.height
	} else {
		prev.PixelX, prev.PixelY, prev.PixelWidth, prev.PixelHeight = 0, 0, 0, 0
	}
	return prev, true
}

// trackWindowState keeps the saved frame current while the app runs: moves,
// resizes and maximize/full-screen changes schedule a debounced write.
func trackWindowState(win *mygo.Window, states *windowStateStore, key string) {
	if win == nil || states == nil {
		return
	}
	capture := func() { states.capture(key, win) }
	win.OnMove(capture)
	win.OnResize(capture)
	win.OnMaximize(capture)
	win.OnUnmaximize(capture)
	win.OnRestore(capture)
	win.OnEnterFullScreen(capture)
	win.OnLeaveFullScreen(capture)
	capture()
}
