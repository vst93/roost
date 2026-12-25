package app

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/core"
)

type sourceKeychain interface {
	Get(string) ([]byte, error)
	Set(string, []byte) error
	Delete(string) error
}

// appKeychain adapts mygo.Secrets to the simple three-method store this app
// snapshots and rolls back. Newer MyGo versions take extra SecretOptions on Set;
// roost does not use them, and keeping the narrow interface keeps test doubles
// and rollback code small.
type appKeychain struct{}

func (appKeychain) Get(key string) ([]byte, error)     { return mygo.Secrets.Get(key) }
func (appKeychain) Set(key string, value []byte) error { return mygo.Secrets.Set(key, value) }
func (appKeychain) Delete(key string) error            { return mygo.Secrets.Delete(key) }

var appSecrets sourceKeychain = appKeychain{}

// secretStore is the credential store this window uses: the system keychain
// normally, or the dev-only file beside settings.json under `mygo dev` (see
// secret_file.go). Tests that inject a store set a.secrets before first use.
func (a *App) secretStore() sourceKeychain {
	a.secretStoreOnce.Do(func() {
		if a.secrets != nil {
			a.secretStoreImpl = a.secrets
			return
		}
		if mygo.IsDev() && a.settings != nil && a.settings.Path() != "" {
			dir := filepath.Dir(a.settings.Path())
			a.secretStoreImpl = openDevSecretFile(filepath.Join(dir, "secrets.dev.json"), appSecrets)
			return
		}
		a.secretStoreImpl = appSecrets
	})
	return a.secretStoreImpl
}

type sourceCredential struct {
	field, value string
	remove       bool
}

// Keychains and JSON cannot share an atomic transaction. Snapshot old values
// first, compensate on failure, and explicitly report a failed compensation.
// Neither provider error text nor secret values can escape into diagnostics.
func writeSourceCredentials(keys sourceKeychain, id core.SourceID, values []sourceCredential) (rollback func() error, err error) {
	type saved struct {
		key     string
		value   []byte
		missing bool
	}
	var old []saved
	var next []sourceCredential
	for _, v := range values {
		if v.value == "" && !v.remove {
			continue
		} // Blank retains the existing credential.
		key := string(id) + "/" + v.field
		previous, err := keys.Get(key)
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return nil, fmt.Errorf("%s", S("local.credentialsFailed"))
		}
		old = append(old, saved{key, previous, errors.Is(err, mygo.ErrSecretNotFound)})
		next = append(next, v)
	}
	written := 0
	rollback = func() error {
		failed := false
		for i := written - 1; i >= 0; i-- {
			var err error
			if old[i].missing {
				err = keys.Delete(old[i].key)
			} else {
				err = keys.Set(old[i].key, old[i].value)
			}
			failed = failed || err != nil
		}
		if failed {
			return fmt.Errorf("%s", S("local.credentialsReview"))
		}
		return nil
	}
	for i, v := range old {
		written = i + 1 // A failed provider write may still have changed its storage.
		var err error
		if next[i].remove {
			err = keys.Delete(v.key)
		} else {
			err = keys.Set(v.key, []byte(next[i].value))
		}
		if err != nil {
			if back := rollback(); back != nil {
				return nil, back
			}
			return nil, fmt.Errorf("%s", S("local.credentialsFailed"))
		}
	}
	return rollback, nil
}

// Clearing authentication is an explicit, confirmed local operation. It does
// not silently switch methods because an input happens to be blank.
func (a *App) clearSourceCredentials() {
	if a.form.editing == nil || a.form.editing.ID == "" {
		return
	}
	if !a.prepareReconnect() {
		return
	}
	id := secretOwner(*a.form.editing)
	if a.form.connectionID != "" {
		id = a.form.connectionID
	}
	_, err := writeSourceCredentials(a.secretStore(), id, []sourceCredential{
		{field: "token", remove: true}, {field: "hermes-token", remove: true}, {field: "user", remove: true}, {field: "pass", remove: true},
		{field: "sshpass", remove: true}, {field: "sshkeypass", remove: true},
	})
	if err != nil {
		a.form.err = err
		a.refresh()
		return
	}
	a.forgetSecrets(id)
	a.cancelFormTest()
	a.form.token.Set("")
	a.form.hermesToken.Set("")
	a.form.user.Set("")
	a.form.pass.Set("")
	a.form.sshPassword.Set("")
	a.form.sshKeyPass.Set("")
	a.form.testMsg = ""
	a.form.err = nil
	a.replaceConnections()
}
