package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
)

type failingKeychain struct{ gets int }

func (k *failingKeychain) Get(string) ([]byte, error) {
	k.gets++
	return nil, errors.New("keychain should not be read")
}
func (k *failingKeychain) Set(string, []byte) error { return nil }
func (k *failingKeychain) Delete(string) error      { return nil }

// The dev store migrates a keychain secret once, keeps it in a 0600 file, and
// never asks the keychain for it again, so a rebuilt debug build stops
// prompting for the login keychain password on every launch.
func TestDevSecretsMigrateOnceToAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.dev.json")
	old := &memKeychain{m: map[string][]byte{"s1/token": []byte("secret-value")}}
	s := openDevSecretFile(path, old)
	got, err := s.Get("s1/token")
	if err != nil || string(got) != "secret-value" {
		t.Fatalf("migrated secret = %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("dev secrets file was not written: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("dev secrets mode = %v, want 0600", info.Mode().Perm())
	}
	// A missing key is marked tried, so the next launch does not prompt for it.
	if _, err := s.Get("s1/missing"); !errors.Is(err, mygo.ErrSecretNotFound) {
		t.Fatalf("missing secret error = %v, want not-found", err)
	}

	reopened := openDevSecretFile(path, &failingKeychain{})
	got, err = reopened.Get("s1/token")
	if err != nil || string(got) != "secret-value" {
		t.Fatalf("reopened secret = %q, %v", got, err)
	}
	if _, err := reopened.Get("s1/missing"); !errors.Is(err, mygo.ErrSecretNotFound) {
		t.Fatalf("reopened missing secret error = %v, want not-found", err)
	}
	if k, ok := reopened.fallback.(*failingKeychain); ok && k.gets != 0 {
		t.Fatalf("reopened store read the keychain %d times", k.gets)
	}

	// Deleting a key stays deleted instead of letting the old keychain value
	// reappear on the next read.
	if err := reopened.Delete("s1/token"); err != nil {
		t.Fatal(err)
	}
	again := openDevSecretFile(path, old)
	if _, err := again.Get("s1/token"); !errors.Is(err, mygo.ErrSecretNotFound) {
		t.Fatalf("deleted secret came back: %v", err)
	}
	if err := again.Set("s1/new", []byte("new-value")); err != nil {
		t.Fatal(err)
	}
	fresh := openDevSecretFile(path, &failingKeychain{})
	if got, err := fresh.Get("s1/new"); err != nil || string(got) != "new-value" {
		t.Fatalf("new secret = %q, %v", got, err)
	}
}
