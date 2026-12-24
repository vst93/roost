//go:build !windows

package main

import "github.com/egoist/mygo"

// nativePixelBounds is only needed on Windows, where displays can have
// different scales and a state keeps pixel bounds beside its DIP bounds.
func nativePixelBounds(*mygo.Window) (int, int, int, int, bool) { return 0, 0, 0, 0, false }
