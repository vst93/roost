//go:build js

package main

// A browser page has no directory to write to: the store keeps its data in the
// page's localStorage, so the name here is only a key prefix.
func configDir() (string, error) { return "roost", nil }
