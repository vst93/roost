package relay

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/youmark/pkcs8"
	"golang.org/x/crypto/ssh"
)

// Private key formats people bring from older tools must all become a signer:
// legacy PEM (with OpenSSL's old encryption), PKCS#8 (with PBES2 encryption),
// OpenSSH's new format, and PuTTY PPK v2 (with and without a passphrase).
func TestParseSSHPrivateKeyFormats(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// 1. legacy PKCS#1 PEM, unencrypted
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	// 2. legacy PEM with OpenSSL's DEK-Info encryption (AES-256-CBC)
	legacyEnc, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey), []byte("pass"), x509.PEMCipherAES256)
	if err != nil {
		t.Fatal(err)
	}
	legacyEncPEM := pem.EncodeToMemory(legacyEnc)
	// 3. SEC 1 EC key
	ecDER, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecDER})
	// 4. PKCS#8 unencrypted
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(edKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8DER})
	// 5. PKCS#8 encrypted (PBES2 + PBKDF2 + AES-256-CBC)
	encDER, err := pkcs8.MarshalPrivateKey(rsaKey, []byte("pass"), nil)
	if err != nil {
		t.Fatal(err)
	}
	encPKCS8PEM := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: encDER})
	// 6. OpenSSH new format, unencrypted and encrypted
	sshBlock, err := ssh.MarshalPrivateKey(edKey, "")
	if err != nil {
		t.Fatal(err)
	}
	sshPEM := pem.EncodeToMemory(sshBlock)
	sshEncBlock, err := ssh.MarshalPrivateKeyWithPassphrase(edKey, "", []byte("pass"))
	if err != nil {
		t.Fatal(err)
	}
	sshEncPEM := pem.EncodeToMemory(sshEncBlock)
	// 7. PuTTY PPK v2: an unencrypted fixture with its own MAC, and a freshly
	// encrypted one with a passphrase.
	ppkPlain := puttyFixture(t, &rsaKey.PublicKey, rsaKey, nil)
	ppkEnc := puttyFixture(t, &rsaKey.PublicKey, rsaKey, []byte("pass"))
	// 8. a cert block ahead of the key must be skipped, not mistaken for it
	withCert := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1, 2, 3}}), rsaPEM...)

	cases := []struct {
		name       string
		pem        []byte
		passphrase string
		badPass    bool
		wantNeed   bool
	}{
		{name: "legacy PEM", pem: rsaPEM},
		{name: "legacy PEM encrypted", pem: legacyEncPEM, passphrase: "pass"},
		{name: "legacy PEM encrypted needs passphrase", pem: legacyEncPEM, wantNeed: true},
		{name: "legacy PEM encrypted wrong passphrase", pem: legacyEncPEM, passphrase: "nope", badPass: true},
		{name: "legacy PEM with a stray passphrase", pem: rsaPEM, passphrase: "pass"},
		{name: "sec1 EC", pem: ecPEM},
		{name: "pkcs8", pem: pkcs8PEM},
		{name: "pkcs8 encrypted", pem: encPKCS8PEM, passphrase: "pass"},
		{name: "pkcs8 encrypted needs passphrase", pem: encPKCS8PEM, wantNeed: true},
		{name: "pkcs8 encrypted wrong passphrase", pem: encPKCS8PEM, passphrase: "nope", badPass: true},
		{name: "openssh", pem: sshPEM},
		{name: "openssh encrypted", pem: sshEncPEM, passphrase: "pass"},
		{name: "openssh encrypted needs passphrase", pem: sshEncPEM, wantNeed: true},
		{name: "openssh encrypted wrong passphrase", pem: sshEncPEM, passphrase: "nope", badPass: true},
		{name: "putty ppk", pem: []byte(ppkPlain)},
		{name: "putty ppk encrypted", pem: []byte(ppkEnc), passphrase: "pass"},
		{name: "putty ppk encrypted needs passphrase", pem: []byte(ppkEnc), wantNeed: true},
		{name: "putty ppk encrypted wrong passphrase", pem: []byte(ppkEnc), passphrase: "nope", badPass: true},
		{name: "putty ppk with a stray passphrase", pem: []byte(ppkPlain), passphrase: "pass"},
		{name: "certificate ahead of the key", pem: withCert},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			signer, err := parseSSHPrivateKey(tc.pem, tc.passphrase)
			switch {
			case tc.wantNeed:
				if !errors.Is(err, errKeyNeedsPassphrase) {
					t.Fatalf("error = %v, want needs-passphrase", err)
				}
			case tc.badPass:
				if !errors.Is(err, errKeyBadPassphrase) {
					t.Fatalf("error = %v, want bad-passphrase", err)
				}
			default:
				if err != nil {
					t.Fatalf("parse failed: %v", err)
				}
				if signer == nil {
					t.Fatal("no signer returned")
				}
			}
		})
	}

	// The parsed keys also fit the configured auth method, both from a path
	// and from bytes (imported key material).
	t.Run("key data auth", func(t *testing.T) {
		if _, err := sshAuthMethods(SSHConfig{Auth: "key", KeyData: rsaPEM}); err != nil {
			t.Fatalf("key data auth failed: %v", err)
		}
		if _, err := sshAuthMethods(SSHConfig{Auth: "key", KeyData: []byte("not a key")}); !errors.Is(err, ErrSSHAuth) {
			t.Fatalf("bad key data error = %v, want ErrSSHAuth", err)
		}
	})
}

func puttyFixture(t *testing.T, pub *rsa.PublicKey, priv *rsa.PrivateKey, password []byte) string {
	t.Helper()
	// SSH wire encoding of the public blob: string "ssh-rsa", mpint e, mpint n.
	putString := func(dst []byte, s []byte) []byte {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(s)))
		dst = append(dst, l[:]...)
		return append(dst, s...)
	}
	putMpint := func(dst []byte, v *big.Int) []byte {
		b := v.Bytes()
		if len(b) > 0 && b[0]&0x80 != 0 {
			b = append([]byte{0}, b...)
		}
		return putString(dst, b)
	}
	pubBlob := putString(nil, []byte("ssh-rsa"))
	pubBlob = putMpint(pubBlob, big.NewInt(int64(pub.E)))
	pubBlob = putMpint(pubBlob, pub.N)
	privBlob := putMpint(nil, priv.D)
	privBlob = putMpint(privBlob, priv.Primes[0])
	privBlob = putMpint(privBlob, priv.Primes[1])
	privBlob = putMpint(privBlob, priv.Precomputed.Qinv)

	encryption := "none"
	stored := privBlob
	macBlob := privBlob
	if len(password) > 0 {
		encryption = "aes256-cbc"
		// PuTTY PPK v2 KDF: the mac key is SHA1("putty-private-key-file-mac-key"
		// + password); the cipher key concatenates SHA1(seq || password); the
		// IV is zero.
		h := sha1.New()
		h.Write([]byte("putty-private-key-file-mac-key"))
		h.Write(password)
		macKey := h.Sum(nil)
		var cipherKey []byte
		for seq := 0; len(cipherKey) < 32; seq++ {
			tb := []byte{0, 0, 0, byte(seq)}
			tb = append(tb, password...)
			sum := sha1.Sum(tb)
			cipherKey = append(cipherKey, sum[:]...)
		}
		padded := append([]byte(nil), privBlob...)
		for len(padded)%aes.BlockSize != 0 {
			padded = append(padded, 0)
		}
		block, err := aes.NewCipher(cipherKey[:32])
		if err != nil {
			t.Fatal(err)
		}
		stored = make([]byte, len(padded))
		cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(stored, padded)
		macBlob = padded
		_ = macKey
	}
	lines := func(b []byte) string {
		s := base64.StdEncoding.EncodeToString(b)
		var out []string
		for len(s) > 64 {
			out = append(out, s[:64])
			s = s[64:]
		}
		out = append(out, s)
		return strings.Join(out, "\n")
	}
	// MAC over the fields: algo, encryption, comment, public blob, private blob.
	mac := sha1.New()
	h := sha1.New()
	h.Write([]byte("putty-private-key-file-mac-key"))
	h.Write(password)
	mac = hmac.New(sha1.New, h.Sum(nil))
	write := func(b []byte) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(b)))
		mac.Write(l[:])
		mac.Write(b)
	}
	write([]byte("ssh-rsa"))
	write([]byte(encryption))
	write([]byte(""))
	write(pubBlob)
	write(macBlob)
	macHex := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("PuTTY-User-Key-File-2: ssh-rsa\nEncryption: %s\nComment: \nPublic-Lines: %d\n%s\nPrivate-Lines: %d\n%s\nPrivate-MAC: %s\n",
		encryption, strings.Count(lines(pubBlob), "\n")+1, lines(pubBlob),
		strings.Count(lines(stored), "\n")+1, lines(stored), macHex)
}

var _ = bytes.TrimSpace
