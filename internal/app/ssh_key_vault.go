package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/core"
)

// The vault keeps imported private keys out of settings.json and out of
// plaintext files: each key is AES-256-GCM encrypted with a random data key
// that itself lives in the system credential store (Android Keystore / iOS
// Keychain / desktop keychain). A device backup therefore carries only
// ciphertext whose key never left the device, which is what makes importing a
// key on a phone acceptable.
const (
	keyVaultSecret = "sshkey-vault"
	keyVaultMagic  = "ROOSTKEY1"
)

type keyVault struct {
	dir     string
	secrets sourceKeychain
}

func (a *App) keyVault() keyVault {
	s := a.vaultSecrets
	if s == nil {
		s = a.secretStore()
	}
	return keyVault{dir: filepath.Join(filepath.Dir(a.settings.Path()), "keys"), secrets: s}
}

func (v keyVault) path(id core.SourceID) string {
	return filepath.Join(v.dir, string(id)+".key")
}

// vaultDataKey reads the installation's wrapping key from the credential
// store, creating it on first import. It is 32 random bytes, well within
// Secrets' size limit everywhere.
func (v keyVault) dataKey(create bool) ([]byte, error) {
	if v.secrets == nil {
		return nil, errors.New("roost: no secret store for the key vault")
	}
	raw, err := v.secrets.Get(keyVaultSecret)
	switch {
	case err == nil:
		key, derr := base64.RawStdEncoding.DecodeString(string(raw))
		if derr != nil || len(key) != 32 {
			return nil, errors.New("roost: the key vault secret is unreadable")
		}
		return key, nil
	case errors.Is(err, mygo.ErrSecretNotFound), isUnsupportedSecret(err):
		if !create {
			return nil, mygo.ErrSecretNotFound
		}
		key := make([]byte, 32)
		if _, rerr := io.ReadFull(rand.Reader, key); rerr != nil {
			return nil, rerr
		}
		if serr := v.secrets.Set(keyVaultSecret, []byte(base64.RawStdEncoding.EncodeToString(key))); serr != nil {
			return nil, serr
		}
		return key, nil
	default:
		return nil, err
	}
}

func isUnsupportedSecret(err error) bool {
	return errors.Is(err, errors.ErrUnsupported)
}

func (v keyVault) seal(key, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := append([]byte(keyVaultMagic), nonce...)
	return gcm.Seal(out, nonce, data, nil), nil
}

func (v keyVault) open(key, sealed []byte) ([]byte, error) {
	if len(sealed) < len(keyVaultMagic)+12 || string(sealed[:len(keyVaultMagic)]) != keyVaultMagic {
		return nil, errors.New("roost: the stored key has an unknown format")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	rest := sealed[len(keyVaultMagic):]
	return gcm.Open(nil, rest[:gcm.NonceSize()], rest[gcm.NonceSize():], nil)
}

// store encrypts data and writes it atomically under the source's vault file.
// It returns the previous file's bytes (nil when absent) so a failed settings
// write can put the old key back.
func (v keyVault) store(id core.SourceID, data []byte) (previous []byte, err error) {
	if len(data) == 0 {
		return nil, errors.New("roost: no key data to store")
	}
	key, err := v.dataKey(true)
	if err != nil {
		return nil, err
	}
	sealed, err := v.seal(key, data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return nil, err
	}
	path := v.path(id)
	if old, rerr := os.ReadFile(path); rerr == nil {
		previous = old
	}
	tmp, err := os.CreateTemp(v.dir, ".key-*")
	if err != nil {
		return previous, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return previous, err
	}
	if _, err := tmp.Write(sealed); err != nil {
		tmp.Close()
		return previous, err
	}
	if err := tmp.Close(); err != nil {
		return previous, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return previous, err
	}
	return previous, nil
}

func (v keyVault) load(id core.SourceID) ([]byte, error) {
	sealed, err := os.ReadFile(v.path(id))
	if err != nil {
		return nil, err
	}
	key, err := v.dataKey(false)
	if err != nil {
		return nil, err
	}
	return v.open(key, sealed)
}

func (v keyVault) restore(id core.SourceID, previous []byte) error {
	if previous == nil {
		err := os.Remove(v.path(id))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(v.dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(v.path(id), previous, 0o600)
}

func (v keyVault) remove(id core.SourceID) error {
	err := os.Remove(v.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func vaultKeyError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("roost: %w", err)
}
