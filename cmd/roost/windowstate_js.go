//go:build js

package main

import "github.com/egoist/mygo"

// Browsers lay out their own viewport and keep no window state.
type windowStateStore struct{}

func newWindowStateStore(string) *windowStateStore { return &windowStateStore{} }
func (*windowStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	return nil, nil
}
func (*windowStateStore) SaveWindowStates(map[string]mygo.WindowState) error { return nil }
func (*windowStateStore) Flush()                                             {}
func trackWindowState(*mygo.Window, *windowStateStore, string)               {}
