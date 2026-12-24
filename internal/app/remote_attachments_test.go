package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type remoteAttachmentFixture struct {
	*mediaFixture
	files   map[string][]byte
	fetched []string
	gate    <-chan struct{}
}

func (f *remoteAttachmentFixture) FetchAttachment(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	f.mu.Lock()
	f.fetched = append(f.fetched, path)
	data, ok := f.files[path]
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if !ok {
		return nil, os.ErrNotExist
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("too large")
	}
	return append([]byte(nil), data...), nil
}

func (f *remoteAttachmentFixture) fetchCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.fetched)
}

func remoteMediaApp(t *testing.T, f *remoteAttachmentFixture) (*App, core.SessionKey, *ui.Tester) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "remote", Kind: core.KindHerdrTUI, Name: "Remote", Remote: true, Transport: "ssh"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "remote", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "remote", ID: "one"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	return a, k, tt
}

func TestRemoteAttachmentPathLoadsImageBytesForPreview(t *testing.T) {
	png := mediaPNG(t)
	remotePath := filepath.Join(t.TempDir(), "roost-uploads-1000", "roost-tNNP8z", "pasted-image.png")
	f := &remoteAttachmentFixture{
		mediaFixture: &mediaFixture{
			session: core.Session{ID: "one", Source: "remote", Title: "Remote", Status: core.StatusIdle, Writable: true},
			events: []core.Event{{
				ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
				Text: "look at this\n" + remotePath,
			}},
		},
		files: map[string][]byte{remotePath: png},
	}
	a, _, tt := remoteMediaApp(t, f)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.fetchCount() == 1 })
	waitForApp(t, a, func() bool {
		rows, _ := a.transcriptRows()
		for _, e := range rows {
			for _, att := range e.Attachments {
				if att.Path == remotePath && bytes.Equal(att.Data, png) {
					return true
				}
			}
		}
		return false
	})
	tt.Frame()
	if !tt.HasText("pasted-image.png") || !tt.HasText("look at this") {
		t.Fatalf("remote image row missing: %v", tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if got := f.fetchCount(); got != 1 {
		t.Fatalf("remote attachment fetched %d times, want once", got)
	}
	cache := a.remoteAttachmentCacheFile("remote", remotePath)
	if data, ok := readAttachmentFile(cache); !ok || !bytes.Equal(data, png) {
		t.Fatalf("remote attachment was not cached locally at %q", cache)
	}
	if err := tt.Click(S("attachment.preview") + ": pasted-image.png"); err != nil {
		t.Fatalf("remote image attachment is not clickable: %v", err)
	}
	tt.Frame()
	if a.attachmentPreview == nil || !bytes.Equal(a.attachmentPreview.Data, png) {
		t.Fatalf("preview did not carry remote image bytes: %+v", a.attachmentPreview)
	}
	if _, ok := a.attachmentImageFor(a.attachmentPreviewSource, *a.attachmentPreview, 2048); !ok {
		t.Fatal("remote image does not decode for the preview")
	}
}

func TestRemoteAttachmentPreviewUpdatesWhenFetchFinishes(t *testing.T) {
	png := mediaPNG(t)
	remotePath := filepath.Join(t.TempDir(), "roost-uploads-1000", "roost-tNNP8z", "pasted-image.png")
	gate := make(chan struct{})
	f := &remoteAttachmentFixture{
		mediaFixture: &mediaFixture{
			session: core.Session{ID: "one", Source: "remote", Title: "Remote", Status: core.StatusIdle, Writable: true},
			events: []core.Event{{
				ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
				Text: "look at this\n" + remotePath,
			}},
		},
		files: map[string][]byte{remotePath: png},
		gate:  gate,
	}
	a, _, tt := remoteMediaApp(t, f)
	tt.Frame()
	waitForApp(t, a, func() bool { return f.fetchCount() == 1 })
	if err := tt.Click(S("attachment.preview") + ": pasted-image.png"); err != nil {
		t.Fatalf("fallback remote image tile is not clickable: %v", err)
	}
	tt.Frame()
	if a.attachmentPreview == nil || len(a.attachmentPreview.Data) != 0 {
		t.Fatalf("preview should start before the fetch finishes: %+v", a.attachmentPreview)
	}
	close(gate)
	waitForApp(t, a, func() bool {
		return a.attachmentPreview != nil && bytes.Equal(a.attachmentPreview.Data, png)
	})
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("attachment.preview")+": pasted-image.png"); !ok {
		t.Fatalf("preview dialog disappeared after remote fetch: %v", tt.Texts())
	}
	if _, ok := a.attachmentImageFor(a.attachmentPreviewSource, *a.attachmentPreview, 2048); !ok {
		t.Fatal("preview did not decode the fetched image after it arrived")
	}
}

func TestSentLocalCopyWinsOverRemoteStagingPath(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "picked.png")
	if err := os.WriteFile(local, []byte("local copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(dir, "remote-host", "picked.png")
	a := &App{}
	k := core.SessionKey{Source: "remote", ID: "one"}
	a.rememberSentAttachments(k, "go", []core.Attachment{{
		Kind: core.AttachmentImage, Name: "picked.png", Path: local,
	}})
	events := []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "go",
		Attachments: []core.Attachment{{Kind: core.AttachmentImage, Name: "picked.png", Path: remote}},
	}}
	a.applySentAttachments(k, events)
	if got := events[0].Attachments[0].Path; got != local {
		t.Fatalf("runtime row kept remote path %q, want local copy %q", got, local)
	}
}
