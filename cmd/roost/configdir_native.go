//go:build !js

package main

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// configDir is roost's own directory, and only its own: nothing here writes to
// an agent's configuration.
func configDir() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		dir = filepath.Join(home, ".roost")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}
