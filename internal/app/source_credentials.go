package app

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/core"
)

type sourceKeychain interface {
	Get(string) ([]byte, error)
	Set(string, []byte) error
	Delete(string) error
}

type sourceCredential struct{ field, value string }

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
	var next [][]byte
	for _, v := range values {
		if v.value == "" {
			continue
		} // Blank retains the existing credential.
		key := string(id) + "/" + v.field
		previous, err := keys.Get(key)
		if err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return nil, fmt.Errorf("%s", S("local.credentialsFailed"))
		}
		old = append(old, saved{key, previous, errors.Is(err, mygo.ErrSecretNotFound)})
		next = append(next, []byte(v.value))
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
		if err := keys.Set(v.key, next[i]); err != nil {
			if back := rollback(); back != nil {
				return nil, back
			}
			return nil, fmt.Errorf("%s", S("local.credentialsFailed"))
		}
	}
	return rollback, nil
}
