package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

type saveAttachmentCall struct {
	path string
	name string
	data []byte
}

func stubSaveAttachment(t *testing.T, dir string) (<-chan saveAttachmentCall, func()) {
	t.Helper()
	calls := make(chan saveAttachmentCall, 4)
	old := saveAttachmentCopy
	saveAttachmentCopy = func(path, name string) (string, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		calls <- saveAttachmentCall{path: path, name: name, data: append([]byte(nil), data...)}
		dest := filepath.Join(dir, "saved-"+name)
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			return "", err
		}
		return dest, nil
	}
	return calls, func() { saveAttachmentCopy = old }
}

func readSaveCall(t *testing.T, calls <-chan saveAttachmentCall) saveAttachmentCall {
	t.Helper()
	select {
	case call := <-calls:
		return call
	case <-time.After(5 * time.Second):
		t.Fatal("save dialog was never called")
		return saveAttachmentCall{}
	}
}

func TestAttachmentPreviewShowsCardInfoAndActions(t *testing.T) {
	png := mediaPNG(t)
	local := filepath.Join(t.TempDir(), "homework.png")
	if err := os.WriteFile(local, png, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Homework", Status: core.StatusIdle, Writable: true},
		events: []core.Event{{
			ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "see image",
			Attachments: []core.Attachment{{
				Kind: core.AttachmentImage, Name: "homework.png", MIME: "image/png", Size: int64(len(png)), Path: local,
			}},
		}},
	}
	_, _, tt := mediaApp(t, f)
	tt.Frame()
	thumb, ok := tt.AccessByRole(ui.RoleButton, S("attachment.preview")+": homework.png")
	if !ok {
		t.Fatalf("image thumbnail missing: %v", tt.Texts())
	}
	for _, want := range []string{"homework.png", S("attachment.image"), "image/png", formatAttachmentSize(int64(len(png))), local} {
		if !strings.Contains(thumb.Description, want) {
			t.Errorf("thumbnail tooltip %q lacks %q", thumb.Description, want)
		}
	}
	if err := tt.Click(S("attachment.preview") + ": homework.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, want := range []string{
		S("attachment.name"), S("attachment.type"), S("attachment.size"),
		S("attachment.format"), S("attachment.location"), S("attachment.path"),
		S("attachment.image"), "image/png", S("attachment.local"), local,
	} {
		if !tt.HasText(want) {
			t.Errorf("preview details lack %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("attachment.save")); !ok {
		t.Errorf("preview has no save button: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, S("attachment.copyImage")); !ok {
		t.Errorf("preview has no copy-image button: %v", tt.Texts())
	}
}

func TestSaveAndCopyLocalImageAttachment(t *testing.T) {
	png := mediaPNG(t)
	dir := t.TempDir()
	local := filepath.Join(dir, "homework.png")
	if err := os.WriteFile(local, png, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Homework", Status: core.StatusIdle, Writable: true},
		events: []core.Event{{
			ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "see image",
			Attachments: []core.Attachment{{
				Kind: core.AttachmentImage, Name: "homework.png", MIME: "image/png", Size: int64(len(png)), Path: local,
			}},
		}},
	}
	a, _, tt := mediaApp(t, f)
	tt.Frame()
	if err := tt.Click(S("attachment.preview") + ": homework.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	calls, restore := stubSaveAttachment(t, dir)
	defer restore()
	if err := tt.Click(S("attachment.save")); err != nil {
		t.Fatal(err)
	}
	call := readSaveCall(t, calls)
	if call.path != local || call.name != "homework.png" || !bytes.Equal(call.data, png) {
		t.Fatalf("saved local image from %q as %q (%d bytes)", call.path, call.name, len(call.data))
	}
	waitForApp(t, a, func() bool {
		return len(a.toasts) > 0 && a.toasts[len(a.toasts)-1].text == fmt.Sprintf(S("attachment.saved"), "homework.png")
	})
	if err := tt.Click(S("attachment.copyImage")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		data, err := tt.ClipboardData().Read(transfer.PNG)
		return err == nil && bytes.Equal(data, png)
	})
	if _, err := tt.ClipboardData().Read(transfer.PNG); err != nil {
		t.Fatalf("copied image is not PNG on the clipboard: %v", err)
	}
	waitForApp(t, a, func() bool {
		return len(a.toasts) > 0 && a.toasts[len(a.toasts)-1].text == S("attachment.copied")
	})
}

func TestSaveAndCopyRemoteImageAttachment(t *testing.T) {
	png := mediaPNG(t)
	dir := t.TempDir()
	remotePath := filepath.Join(dir, "roost-uploads-1000", "roost-tNNP8z", "pasted-image.png")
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
	if err := tt.Click(S("attachment.preview") + ": pasted-image.png"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	calls, restore := stubSaveAttachment(t, dir)
	defer restore()
	if err := tt.Click(S("attachment.save")); err != nil {
		t.Fatal(err)
	}
	call := readSaveCall(t, calls)
	if call.name != "pasted-image.png" || !bytes.Equal(call.data, png) {
		t.Fatalf("remote save = %q (%d bytes), want pasted-image.png with fetched bytes", call.name, len(call.data))
	}
	if want := a.remoteAttachmentCacheFile("remote", remotePath); call.path != want {
		t.Fatalf("remote save read %q, want local cache %q", call.path, want)
	}
	waitForApp(t, a, func() bool { return len(a.toasts) > 0 })
	if err := tt.Click(S("attachment.copyImage")); err != nil {
		t.Fatal(err)
	}
	waitForApp(t, a, func() bool {
		data, err := tt.ClipboardData().Read(transfer.PNG)
		return err == nil && bytes.Equal(data, png)
	})
}

func TestSaveRemoteFileAttachmentFromCard(t *testing.T) {
	dir := t.TempDir()
	remotePath := filepath.Join(dir, "roost-uploads-1000", "roost-tNNP8z", "notes.txt")
	content := []byte("homework notes\n")
	f := &remoteAttachmentFixture{
		mediaFixture: &mediaFixture{
			session: core.Session{ID: "one", Source: "remote", Title: "Remote", Status: core.StatusIdle, Writable: true},
			events: []core.Event{{
				ID: "u1", Kind: core.EventMessage, Role: core.RoleUser,
				Text: "see file\n" + remotePath,
			}},
		},
		files: map[string][]byte{remotePath: content},
	}
	a, _, tt := remoteMediaApp(t, f)
	tt.Frame()
	title := S("attachment.save") + ": notes.txt"
	if _, ok := tt.AccessByRole(ui.RoleButton, title); !ok {
		t.Fatalf("file card has no save button %q: %v", title, tt.Texts())
	}
	calls, restore := stubSaveAttachment(t, dir)
	defer restore()
	if err := tt.Click(title); err != nil {
		t.Fatal(err)
	}
	call := readSaveCall(t, calls)
	if call.name != "notes.txt" || !bytes.Equal(call.data, content) {
		t.Fatalf("remote file save = %q %q", call.name, call.data)
	}
	waitForApp(t, a, func() bool { return len(a.toasts) > 0 })
	if got := f.fetchCount(); got != 1 {
		t.Fatalf("remote file fetched %d times, want once", got)
	}
}
