package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestPendingQueuePersistsClonesAndValidates(t *testing.T) {
	dir := t.TempDir()
	l := OpenLocal(dir)
	k := core.SessionKey{Source: "A", ID: "same"}
	at := time.Unix(1700000000, 0)
	if err := l.Update(k, func(s *SessionLocal) {
		s.Pending = []PendingMessage{{
			ID: 7, Text: "queued", At: at, State: "failed", Error: "boom",
			Attachments: []PendingAttachment{{
				Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png",
				Path: "/tmp/shot.png", Data: []byte("bytes"),
			}},
		}}
		s.PendingPaused = true
	}); err != nil {
		t.Fatal(err)
	}
	reopened := OpenLocal(filepath.Dir(l.Path()))
	got := reopened.Get(k)
	if len(got.Pending) != 1 || got.Pending[0].Text != "queued" || got.Pending[0].State != "failed" ||
		len(got.Pending[0].Attachments) != 1 || !reflect.DeepEqual(got.Pending[0].Attachments[0].Data, []byte("bytes")) || !got.PendingPaused {
		t.Fatalf("durable pending = %+v", got)
	}
	got.Pending[0].Attachments[0].Data[0] = 'X'
	got.Pending[0].Text = "changed"
	if again := reopened.Get(k); again.Pending[0].Text != "queued" || again.Pending[0].Attachments[0].Data[0] != 'b' {
		t.Fatal("Get did not clone pending state")
	}
	for _, raw := range []string{
		`{"A\u0000same":{"pending":[{"text":"x","state":"bogus"}]}}`,
		`{"A\u0000same":{"pending":[{"text":" ","attachments":[]}]}}`,
	} {
		bad := t.TempDir()
		p := filepath.Join(bad, "local.json")
		if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if OpenLocal(bad).Err() == nil {
			t.Fatalf("invalid pending accepted: %s", raw)
		}
	}
}
