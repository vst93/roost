package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

type testKeys struct {
	data         map[string]string
	writes       int
	failAt       int
	failRollback bool
}

func (k *testKeys) Get(key string) ([]byte, error) {
	v, ok := k.data[key]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return []byte(v), nil
}
func (k *testKeys) Set(key string, v []byte) error {
	k.writes++
	k.data[key] = string(v)
	if k.writes == k.failAt || (k.failRollback && k.writes > k.failAt) {
		return errors.New("ISOLATED_PRIVATE_PROVIDER_ERROR")
	}
	return nil
}
func (k *testKeys) Delete(key string) error { delete(k.data, key); return nil }
func TestSourceCredentialRollbackAndPrivacy(t *testing.T) {
	for _, fail := range []int{0, 1, 2} {
		k := &testKeys{data: map[string]string{"s/token": "old"}, failAt: fail}
		rollback, err := writeSourceCredentials(k, "s", []sourceCredential{{field: "token", value: "new"}, {field: "user", value: "account"}})
		if fail == 0 {
			if err != nil {
				t.Fatal(err)
			}
			if err := rollback(); err != nil {
				t.Fatal(err)
			}
		} else if err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatal("missing or unsafe error", err)
		}
		if k.data["s/token"] != "old" || k.data["s/user"] != "" {
			t.Fatal("not restored", k.data)
		}
	}
	k := &testKeys{data: map[string]string{"s/token": "old"}, failAt: 1, failRollback: true}
	_, err := writeSourceCredentials(k, "s", []sourceCredential{{field: "token", value: "new"}})
	if err == nil || err.Error() != S("local.credentialsReview") {
		t.Fatal("rollback failure not explicit", err)
	}
}

func TestSourceCredentialExplicitClear(t *testing.T) {
	k := &testKeys{data: map[string]string{"s/token": "saved", "s/user": "user", "s/pass": "pass"}}
	_, err := writeSourceCredentials(k, "s", []sourceCredential{{field: "token", value: ""}})
	if err != nil || k.data["s/token"] != "saved" {
		t.Fatal("blank unexpectedly cleared", err)
	}
	rollback, err := writeSourceCredentials(k, "s", []sourceCredential{{field: "token", remove: true}, {field: "user", remove: true}, {field: "pass", remove: true}})
	if err != nil || len(k.data) != 0 {
		t.Fatal("explicit clear failed", err)
	}
	if err := rollback(); err != nil || k.data["s/token"] != "saved" || k.data["s/user"] != "user" || k.data["s/pass"] != "pass" {
		t.Fatal("clear rollback failed", err)
	}
}
