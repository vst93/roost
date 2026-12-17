package app

import (
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalRecoveryBlocksSendPreservesEditorAndDoesNotDrain(t *testing.T) {
	a := newTestNoSource(t)
	defer a.client.Close()
	p := filepath.Join(filepath.Dir(a.settings.Path()), "local.json")
	raw := `CORRUPT PRIVATE DRAFT`
	os.WriteFile(p, []byte( // Back to sidebar must not bypass unsaved guard.
		raw), 0600)
	a.local = store.OpenLocal(filepath.Dir(p))
	a.client.Add(t.Context(), core.Source{ID: "A", Kind: core.KindHermes}, func(core.Source) (adapter.Adapter, error) {
		return composerFixture{}, nil
	})
	until := time.Now().Add(time.Second)
	for len(a.client.Sessions()) != 3 && time.Now().Before(until) {
		waitTickOf(a)
	}
	k := core.SessionKey{Source: "A", ID: "recent"}
	a.selected.Set(k)
	a.hasSel.Set(true)
	a.composer.Set("NEW MEMORY DRAFT")
	a.send()
	if !a.localRecovery || a.composer.Get() != "NEW MEMORY DRAFT" {
		t.Fatal("send cleared memory/failed to explain")
	}
	if a.prepareReconnect() {
		t.Fatal("reconnect bypassed local seal")
	}
	a.localRecovery = false
	a.showSessionList()
	if !a.hasSel.Get() || a.composer.Get() != "NEW MEMORY DRAFT" {
		t.Fatal("Back hid unsaved draft")
	}
	a.hasSel.Set(false)
	a.open(core.SessionKey{Source: "A", ID: "need"})
	if a.selected.Get() != k || a.composer.Get() != "NEW MEMORY DRAFT" {
		t.Fatal("hidden editor lost draft")
	}
	a.openLocalRecovery()
	a.retryLocalState()
	if a.localRecoveryNotice != "local.retryFailed" {
		t.Fatal("corrupt retry false success")
	}
	if strings.Contains(a.localRecoveryNotice, raw) {
		t.Fatal("private data in recovery notice")
	}
	os.WriteFile(p, []byte(`{"A\u0000recent":{"draft":"RECOVERED DRAFT","queue":["HELD"],"queueSending":true}}`), 0600)
	a.retryLocalState()
	if a.localRecoveryNotice != "local.conflict" || a.composer.Get() != "NEW MEMORY DRAFT" {
		t.Fatal("conflict discarded editor")
	}
	a.composer.Set("")
	a.retryLocalState()
	if a.localRecovery || a.composer.Get() != "RECOVERED DRAFT" || a.local.Err() != nil {
		t.Fatal("recovery did not restore draft")
	}
	st := a.local.Get(k)
	if !st.QueuePaused || !st.QueueSending || len(st.Queue) != 1 {
		t.Fatal("recovery lost uncertainty")
	}
	a.applyNotice(core.Notice{Source: "A", Session: k.ID, Status: core.StatusIdle})
	if len(a.queueOf(k)) != 1 || len(a.draining) != 0 {
		t.Fatal("recovery auto-sent")
	}
}
