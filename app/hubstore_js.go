//go:build js

package main

import (
	"errors"
	"syscall/js"

	"github.com/vst93/roost/internal/i18n"
)

// webStore is the browser's localStorage, which is where the web build keeps
// the hub (roost.hub / roost.token). It is the only platform store: the
// desktop build has none, so its hub lives in the environment.
func webStore() hubKV { return localStorage{} }

// localStorage reads and writes the page's origin-scoped storage.
//
// Every call is wrapped: a browser throws from localStorage when storage is
// denied (private windows, a third-party iframe, a page with cookies blocked),
// and syscall/js turns a JavaScript exception into a Go panic. Losing the
// setting is a nuisance; taking the app down is not.
type localStorage struct{}

func (localStorage) Get(key string) (value string) {
	defer func() { _ = recover() }()
	item := js.Global().Get("localStorage").Call("getItem", key)
	if item.IsNull() || item.IsUndefined() {
		return ""
	}
	return item.String()
}

func (localStorage) Set(key, value string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New(i18n.S(i18n.KeyBrowserNoStore))
		}
	}()
	js.Global().Get("localStorage").Call("setItem", key, value)
	return nil
}
