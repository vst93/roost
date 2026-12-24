package app

import (
	"testing"

	"github.com/vst93/roost/internal/core"
)

// A pasted image has no path of its own when the composer stores it: it is
// bytes with a name. A terminal-backed agent writes the materialized path into
// its own transcript, so the reloaded row ends with that path as a bare line.
// It still has to match the sent message, or the local copy (and its bytes)
// is lost when the window resumes or a terminal view returns.
func TestReloadedImagePromptMatchesItsSentBytes(t *testing.T) {
	png := mediaPNG(t)
	sent := &core.Event{
		Role: core.RoleUser, Kind: core.EventMessage, Text: "look at this",
		Attachments: []core.Attachment{{Kind: core.AttachmentImage, Name: "pasted-image.png", MIME: "image/png", Size: int64(len(png)), Data: png}},
	}
	runtime := core.Event{
		ID: "u1", Role: core.RoleUser, Kind: core.EventMessage,
		Text: "look at this\n/nonexistent/remote/roost-tNNP8z/pasted-image.png",
	}
	if !messageMatchesSent(runtime, sent) {
		t.Fatal("the reloaded prompt with a bare image path did not match the sent image")
	}
	a := &App{}
	k := core.SessionKey{Source: "media", ID: "one"}
	a.rememberSentAttachments(k, "look at this", sent.Attachments)
	events := []core.Event{runtime}
	a.applySentAttachments(k, events)
	events = projectAttachmentRefs(events)
	if len(events) != 1 || events[0].Text != "look at this" {
		t.Fatalf("projected events = %+v", events)
	}
	if len(events[0].Attachments) != 1 || len(events[0].Attachments[0].Data) != len(png) {
		t.Fatalf("attachment bytes were lost on reload: %+v", events[0].Attachments)
	}
	if _, ok := a.attachmentImage(events[0].Attachments[0], 512); !ok {
		t.Fatal("the reloaded image does not decode from its retained bytes")
	}
}
