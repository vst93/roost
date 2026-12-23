package app

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/egoist/mygo"
)

// devSecretFile is the development-only credential store.
//
// A development build is re-signed on every rebuild, so macOS asks for the
// login keychain password each time such a build reads an item another build
// stored. Keeping development credentials in a 0600 file beside settings.json
// avoids those prompts; release builds still use the system keychain through
// mygo.Secrets. Existing keychain items are migrated once, on first read.
type devSecretFile struct {
	mu       sync.Mutex
	path     string
	values   map[string][]byte
	migrated map[string]bool
	pending  map[string]chan struct{}
	fallback sourceKeychain
	err      error
}

type devSecretData struct {
	Values   map[string]string `json:"values,omitempty"`
	Migrated []string          `json:"migrated,omitempty"`
}

// openDevSecretFile reads the dev secrets file, falling back once per key to
// the keychain it replaces. A missing file is an empty store.
func openDevSecretFile(path string, fallback sourceKeychain) *devSecretFile {
	s := &devSecretFile{
		path: path, values: map[string][]byte{}, migrated: map[string]bool{},
		pending: map[string]chan struct{}{}, fallback: fallback,
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		s.err = err
		return s
	}
	var data devSecretData
	if err := json.Unmarshal(raw, &data); err != nil {
		s.err = err
		return s
	}
	for key, encoded := range data.Values {
		value, err := base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			s.err = err
			return s
		}
		s.values[key] = value
	}
	for _, key := range data.Migrated {
		s.migrated[key] = true
	}
	return s
}

func (s *devSecretFile) Get(key string) ([]byte, error) {
	for {
		s.mu.Lock()
		if s.err != nil {
			s.mu.Unlock()
			return nil, s.err
		}
		if value, ok := s.values[key]; ok {
			s.mu.Unlock()
			return append([]byte(nil), value...), nil
		}
		if ch, ok := s.pending[key]; ok {
			s.mu.Unlock()
			<-ch
			continue
		}
		if s.fallback == nil || s.migrated[key] {
			s.mu.Unlock()
			return nil, mygo.ErrSecretNotFound
		}
		// One look at the old keychain entry: whatever it says, this key is not
		// asked again, so a dismissed prompt cannot come back on every launch.
		// The lock is released while the system may ask, so another read of
		// another key does not wait on the dialog.
		done := make(chan struct{})
		s.pending[key] = done
		s.migrated[key] = true
		s.mu.Unlock()

		value, err := s.fallback.Get(key)

		s.mu.Lock()
		if err == nil {
			s.values[key] = append([]byte(nil), value...)
		}
		_ = s.saveLocked()
		delete(s.pending, key)
		close(done)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), value...), nil
	}
}

func (s *devSecretFile) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.values[key] = append([]byte(nil), value...)
	s.migrated[key] = true
	return s.saveLocked()
}

func (s *devSecretFile) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	_, had := s.values[key]
	if !had && s.migrated[key] {
		return nil
	}
	delete(s.values, key)
	// A deleted secret must not be resurrected from the keychain on next read.
	s.migrated[key] = true
	return s.saveLocked()
}

func (s *devSecretFile) saveLocked() error {
	data := devSecretData{Values: make(map[string]string, len(s.values))}
	for key, value := range s.values {
		data.Values[key] = base64.RawStdEncoding.EncodeToString(value)
	}
	for key := range s.migrated {
		data.Migrated = append(data.Migrated, key)
	}
	sort.Strings(data.Migrated)
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".secrets-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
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
