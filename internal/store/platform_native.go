//go:build !js

package store

import (
	"errors"
	"os"
	"path/filepath"
)

// readData reads one stored file. A missing file is reported as os.ErrNotExist.
func readData(path string) ([]byte, error) { return os.ReadFile(path) }

// writeData replaces one stored file. The desktop writes a temporary file and
// renames it, so a crash mid-write leaves the previous content rather than
// half of the new one.
func writeData(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".store-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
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
	return os.Rename(name, path)
}

// removeData deletes one stored file. A missing file is already removed.
func removeData(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// dataDir is the directory the store's files live in.
func dataDir(name string) string { return name }
