package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type memKeychain struct{ m map[string][]byte }

func (k *memKeychain) Get(key string) ([]byte, error) {
	if k.m == nil {
		k.m = map[string][]byte{}
	}
	v, ok := k.m[key]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return append([]byte(nil), v...), nil
}
func (k *memKeychain) Set(key string, value []byte) error {
	if k.m == nil {
		k.m = map[string][]byte{}
	}
	k.m[key] = append([]byte(nil), value...)
	return nil
}
func (k *memKeychain) Delete(key string) error { delete(k.m, key); return nil }

// An imported private key must not sit in plaintext in the app's data
// directory: the vault encrypts it with a wrapping key that lives in the
// system credential store.
func TestKeyVaultEncryptsImportedKeysAtRest(t *testing.T) {
	dir := t.TempDir()
	settings, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{settings: settings, vaultSecrets: &memKeychain{}}
	v := a.keyVault()
	keyPEM := []byte("imported-key-bytes-1234567890")
	if _, err := v.store("s1", keyPEM); err != nil {
		t.Fatalf("store: %v", err)
	}
	raw, err := os.ReadFile(v.path("s1"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, keyPEM) || bytes.Contains(raw, []byte("imported-key")) {
		t.Fatal("the imported key is stored in plaintext")
	}
	got, err := v.load("s1")
	if err != nil || !bytes.Equal(got, keyPEM) {
		t.Fatalf("load = %q, %v", got, err)
	}
	if err := v.remove("s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.load("s1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load after remove = %v, want not-exist", err)
	}
	// A different credential store cannot unwrap the file (as on a restored
	// device whose keystore key never left the old one).
	other := &App{settings: settings, vaultSecrets: &memKeychain{}}
	v2 := other.keyVault()
	if _, err := v2.store("s1", keyPEM); err != nil {
		t.Fatal(err)
	}
	if _, err := v.load("s1"); err == nil {
		t.Fatal("a key from another installation decrypted the vault")
	}
}

// Android's file picker hands the app a temporary copy in its cache; picking a
// key there imports the bytes into the form, to be saved into the vault, and
// deletes the cache copy.
func TestPhoneImportsPickedSSHKey(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	pickedDir := filepath.Join(tmp, "picked", "42")
	if err := os.MkdirAll(pickedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	picked := filepath.Join(pickedDir, "id_ed25519")
	keyPEM := []byte("imported-key-bytes-1234567890")
	if err := os.WriteFile(picked, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	old := openSSHKeyPicker
	openSSHKeyPicker = func(_ *mygo.Window, _, _ string) (string, error) { return picked, nil }
	t.Cleanup(func() { openSSHKeyPicker = old })

	a := settingsSourcesApp(t, settingsRemote)
	a.platform = "android"
	a.vaultSecrets = &memKeychain{}
	a.editSource(core.Source{Kind: core.KindHerdrTUI, Remote: true})
	if a.form.sshAuth.Get() != 1 {
		t.Fatalf("a new SSH source on a phone defaults to auth %d, want private key (1)", a.form.sshAuth.Get())
	}
	a.form.sshHost.Set("dev.example.com")
	a.form.sshUser.Set("ubuntu")
	a.pickSSHKeyPath()
	waitForApp(t, a, func() bool { return a.form.sshKeyLabel.Get() == "id_ed25519" })
	if !bytes.Equal(a.form.sshKeyData, keyPEM) {
		t.Fatalf("imported key data = %q", a.form.sshKeyData)
	}
	if a.form.sshKeyPath.Get() != "" {
		t.Fatalf("a phone key left a path in the form: %q", a.form.sshKeyPath.Get())
	}
	if _, err := os.Stat(picked); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the picker's cache copy is still there: %v", err)
	}
	src := a.formSource()
	if !src.SSHKeyStored || src.SSHKeyName != "id_ed25519" || src.SSHKeyPath != "" {
		t.Fatalf("form source = %+v", src)
	}
	if err := validateRemoteSource(src); err != nil {
		t.Fatalf("imported key source was rejected: %v", err)
	}
	if err := a.validateRemoteForm(src); err != nil {
		t.Fatalf("phone form validation rejected the pending key: %v", err)
	}
	if sec := a.formSSHSecrets(); !bytes.Equal(sec.keyData, keyPEM) {
		t.Fatal("form SSH probe did not carry the imported key")
	}

	// Once saved, the descriptor names the stored key and the vault serves it.
	saved := src
	saved.ID = "s1"
	saved.ConnectionID = ""
	if _, err := a.keyVault().store(saved.ID, keyPEM); err != nil {
		t.Fatal(err)
	}
	if err := a.validateRemoteForm(saved); err != nil {
		t.Fatalf("saved imported key was rejected: %v", err)
	}
	a.form.sshKeyData = nil
	a.form.sshKeyLabel.Set("id_ed25519")
	a.form.editing = &saved
	if sec := a.formSSHSecrets(); !bytes.Equal(sec.keyData, keyPEM) {
		t.Fatal("editing a saved imported key did not read it from the vault")
	}
	a.secretCache = map[string]string{"s1/sshkeypass": ""}
	cfg := a.sshConfig(saved, "", "herdr")
	if cfg.KeyPath != "" || !bytes.Equal(cfg.KeyData, keyPEM) {
		t.Fatalf("ssh config did not carry the vault's key: path=%q data=%q", cfg.KeyPath, cfg.KeyData)
	}
}

// A phone connects to remote sources; its settings must not open on the
// loopback scanner of the phone itself.
func TestPhoneSettingsDefaultToRemoteSources(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "android"
	a.openSettings()
	if a.settingsSection != settingsRemote {
		t.Fatalf("phone settings section = %v, want remote", a.settingsSection)
	}
	a.discoverLocal()
	if a.discovery.loading || len(a.discovery.results) != 0 {
		t.Fatalf("a phone scanned local services: %+v", a.discovery.results)
	}
}

func TestNetworkBlockedFailureIsNamed(t *testing.T) {
	title, hint := sourceFailure(fmt.Errorf("dial tcp: %w", os.ErrPermission))
	if title != S("source.networkBlocked") || hint != S("source.networkBlockedHint") {
		t.Fatalf("permission failure = %q / %q", title, hint)
	}
}

func TestLoopbackHintOnPhone(t *testing.T) {
	a := newTestNoSource(t)
	a.platform = "android"
	loop := core.Source{ID: "h", Kind: core.KindHermes, Addr: "http://127.0.0.1:9119"}
	if got := a.sourceHint(loop, "generic"); got != S("source.phoneLoopbackHint") {
		t.Fatalf("phone loopback hint = %q", got)
	}
	lan := core.Source{ID: "h", Kind: core.KindHermes, Addr: "http://192.168.1.5:9119"}
	if got := a.sourceHint(lan, "generic"); got != "generic" {
		t.Fatalf("LAN hint was replaced: %q", got)
	}
	ssh := core.Source{ID: "h", Kind: core.KindHerdrTUI, Transport: "ssh", Addr: "http://127.0.0.1:9119"}
	if got := a.sourceHint(ssh, "generic"); got != "generic" {
		t.Fatalf("SSH hint was replaced: %q", got)
	}
	// A desktop keeps the generic hint even for a loopback source.
	d := newTestNoSource(t)
	if got := d.sourceHint(loop, "generic"); got != "generic" {
		t.Fatalf("desktop hint was replaced: %q", got)
	}
}
