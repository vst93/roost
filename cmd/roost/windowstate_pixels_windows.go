//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

var procGetWindowRect = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowRect")

type nativeRect struct{ left, top, right, bottom int32 }

func nativePixelBounds(win *mygo.Window) (int, int, int, int, bool) {
	hwnd := win.NativeHandle()
	if hwnd == 0 {
		return 0, 0, 0, 0, false
	}
	var r nativeRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if ok == 0 {
		return 0, 0, 0, 0, false
	}
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0, false
	}
	return int(r.left), int(r.top), w, h, true
}
