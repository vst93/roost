//go:build js

package store

import (
	"io/fs"
	"syscall/js"
)

// A browser has no file system. Settings, drafts and queues live in the page's
// own localStorage, keyed by the store's file name, so they survive a reload
// and stay on the machine the browser runs on. dataDir is the key prefix.

const storagePrefix = "roost/"

func storage() js.Value {
	return js.Global().Get("localStorage")
}

func readData(path string) ([]byte, error) {
	v := storage().Call("getItem", storagePrefix+path)
	if v.IsNull() || v.IsUndefined() {
		return nil, fs.ErrNotExist
	}
	return []byte(v.String()), nil
}

func writeData(path string, data []byte) error {
	storage().Call("setItem", storagePrefix+path, string(data))
	return nil
}

func removeData(path string) error {
	storage().Call("removeItem", storagePrefix+path)
	return nil
}

// dataDir keeps the desktop's file names as storage keys.
func dataDir(name string) string {
	if name == "" {
		return "default"
	}
	return name
}
