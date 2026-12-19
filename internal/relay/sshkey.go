package relay

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/kayrus/putty"
	"github.com/youmark/pkcs8"
	"golang.org/x/crypto/ssh"
)

// Private key problems a person can act on, kept apart from ErrSSHAuth's
// wording so the callers can name the one that happened without echoing the
// key or its passphrase.
var (
	errKeyNeedsPassphrase = errors.New("ssh: private key needs a passphrase")
	errKeyBadPassphrase   = errors.New("ssh: private key could not be decrypted with that passphrase")
	errKeyUnsupported     = errors.New("ssh: unsupported private key format")
)

// parseSSHPrivateKey reads the private key formats ssh clients meet in the
// wild, old and new:
//
//   - OpenSSH's own format (unencrypted, and bcrypt-encrypted)
//   - PKCS#1 / SEC 1 PEM ("RSA PRIVATE KEY", "EC PRIVATE KEY", "DSA PRIVATE KEY"),
//     including OpenSSL's legacy Proc-Type/DEK-Info encryption
//   - unencrypted PKCS#8 ("PRIVATE KEY") and encrypted PKCS#8
//     ("ENCRYPTED PRIVATE KEY", PBES2)
//   - PuTTY PPK v2 and v3 (RSA, DSA, ECDSA, Ed25519, with or without a passphrase)
//
// A PEM file that also carries certificates or public keys is walked to the
// first private-key block instead of being refused as an unsupported block.
func parseSSHPrivateKey(data []byte, passphrase string) (ssh.Signer, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	if bytes.HasPrefix(trimmed, []byte("PuTTY-User-Key-File-")) {
		return parsePuttyKey(trimmed, passphrase)
	}
	for rest := trimmed; ; {
		block, next := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = next
		// Skip certificates, public keys and parameter blocks: a file that
		// bundles a certificate ahead of its key still yields the key.
		if !strings.Contains(block.Type, "PRIVATE KEY") {
			continue
		}
		signer, err := parsePEMPrivateKey(block, passphrase)
		if err != nil {
			return nil, err
		}
		if signer != nil {
			return signer, nil
		}
	}
	return nil, fmt.Errorf("%w: no private key block found", errKeyUnsupported)
}

func parsePEMPrivateKey(block *pem.Block, passphrase string) (ssh.Signer, error) {
	encoded := pem.EncodeToMemory(block)
	switch block.Type {
	case "ENCRYPTED PRIVATE KEY":
		if passphrase == "" {
			return nil, errKeyNeedsPassphrase
		}
		key, err := pkcs8.ParsePKCS8PrivateKey(block.Bytes, []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errKeyBadPassphrase, err)
		}
		signer, err := ssh.NewSignerFromKey(key)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errKeyUnsupported, err)
		}
		return signer, nil
	case "OPENSSH PRIVATE KEY", "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "DSA PRIVATE KEY":
		// ssh.ParsePrivateKey already knows all of these, including the legacy
		// PEM encryption and OpenSSH's bcrypt KDF. A passphrase typed for a key
		// that turns out not to be encrypted is accepted rather than refused.
		if passphrase != "" {
			signer, err := ssh.ParsePrivateKeyWithPassphrase(encoded, []byte(passphrase))
			if err == nil {
				return signer, nil
			}
			var missing *ssh.PassphraseMissingError
			switch {
			case errors.As(err, &missing):
				return nil, errKeyNeedsPassphrase
			case errors.Is(err, x509.IncorrectPasswordError):
				return nil, fmt.Errorf("%w: %v", errKeyBadPassphrase, err)
			case strings.Contains(err.Error(), "not an encrypted key"):
				// Fall through to the unencrypted parse below.
			default:
				return nil, fmt.Errorf("%w: the private key could not be read: %v", errKeyUnsupported, err)
			}
		}
		signer, err := ssh.ParsePrivateKey(encoded)
		if err == nil {
			return signer, nil
		}
		var missing *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &missing):
			return nil, errKeyNeedsPassphrase
		case strings.Contains(err.Error(), "unsupported key type"):
			return nil, fmt.Errorf("%w: %v", errKeyUnsupported, err)
		default:
			return nil, fmt.Errorf("%w: the private key could not be read: %v", errKeyUnsupported, err)
		}
	default:
		return nil, fmt.Errorf("%w: pem block %q", errKeyUnsupported, block.Type)
	}
}

func parsePuttyKey(data []byte, passphrase string) (ssh.Signer, error) {
	key, err := putty.New(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errKeyUnsupported, err)
	}
	// An unencrypted PPK (Encryption: none) still authenticates its private
	// blob against a MAC derived from the empty passphrase, so the passphrase
	// the person typed for something else must not be fed to it.
	password := ""
	if key.Encryption != "none" {
		if passphrase == "" {
			return nil, errKeyNeedsPassphrase
		}
		password = passphrase
	}
	raw, err := key.ParseRawPrivateKey([]byte(password))
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "expecting password"):
			return nil, errKeyNeedsPassphrase
		case key.Encryption != "none":
			return nil, fmt.Errorf("%w: %v", errKeyBadPassphrase, err)
		default:
			return nil, fmt.Errorf("%w: %v", errKeyUnsupported, err)
		}
	}
	signer, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errKeyUnsupported, err)
	}
	return signer, nil
}

// readSSHKeyData is readSSHKey for key material already in hand (a key
// imported into roost's own storage).
func readSSHKeyData(data []byte, passphrase string) (ssh.Signer, error) {
	signer, err := parseSSHPrivateKey(data, passphrase)
	if err == nil {
		return signer, nil
	}
	switch {
	case errors.Is(err, errKeyNeedsPassphrase):
		return nil, fmt.Errorf("%w: the private key needs a passphrase", ErrSSHAuth)
	case errors.Is(err, errKeyBadPassphrase):
		return nil, fmt.Errorf("%w: the private key could not be decrypted with that passphrase", ErrSSHAuth)
	case errors.Is(err, errKeyUnsupported):
		return nil, fmt.Errorf("%w: the private key could not be read", ErrSSHAuth)
	default:
		return nil, fmt.Errorf("%w: the private key could not be read", ErrSSHAuth)
	}
}
