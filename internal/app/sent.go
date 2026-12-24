package app

import (
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// The optimistic row
//
// A message a person sends is drawn at once, before the runtime reports it
// back, because a composer that only empties on the next read looks like a key
// that did nothing (see send()). That row is an echo: it lives in a.sent, keyed
// by session, and is only ever a stand-in for the runtime's own copy.
//
// Two things make it go away:
//
//   - The read contains the runtime's copy. Recognising it is not an equality
//     test on the raw bytes: a terminal-backed runtime stores the attachment
//     references the adapter appended ("see this\n@/tmp/shot.png", or Hermes's
//     "@file:notes.txt"), and a runtime may rewrite whitespace. So the match
//     compares the message's own words against the event's text with the
//     attachment reference lines removed.
//   - The runtime does not report messages as rows at all (a herdr pane is one
//     screen event). Then there is no row to match, and the echo must not sit
//     at the end of the transcript forever: it is dropped once a read after
//     acceptance has come back, or the turn is over, or a short age has passed.
//
// Without the second rule a message sent to a screen-backed source stayed at
// the foot of the conversation for the rest of the window's life, in every
// session it was switched to, because nothing could ever match it.

// sentMeta is what the echo remembers beyond its event: when the transport
// accepted the message, how many reads have completed since, and how many rows
// of the conversation already carried this text when it was sent. The last one
// is what keeps a repeated prompt ("continue", "yes") from being mistaken for
// its own echo: the runtime's copy is one row more than the baseline.
type sentMeta struct {
	accepted time.Time
	reads    int
	baseline int
}

// sentEchoMaxAge bounds how long an echo may outlive its acceptance when no
// read ever confirms or refutes it. A runtime that has not reported a message
// back in this long is not going to.
const sentEchoMaxAge = 30 * time.Second

// sentEchoReads is how many completed reads after acceptance are enough to
// conclude that a row-reporting runtime is not going to report this message.
const sentEchoReads = 3

func normalizeMessageText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// attachmentRefLine reports whether line is one of the references an adapter
// appends for an attachment: "@path", "@file:path", "@\"path with spaces\"",
// or the bare path, naming one of the message's own attachments.
func attachmentRefLine(line string, atts []core.Attachment) bool {
	l := strings.TrimSpace(line)
	if l == "" {
		return false
	}
	forms := func(ref string) bool {
		return l == ref ||
			l == "@"+ref ||
			l == "@\""+ref+"\"" ||
			l == "@'"+ref+"'" ||
			l == "@file:"+ref
	}
	for _, att := range atts {
		if att.Path != "" && forms(att.Path) {
			return true
		}
		if att.Name != "" && forms(att.Name) {
			return true
		}
	}
	// A reference the runtime rewrote (Hermes stages the file under its own
	// path and answers "@file:<staged>", and a terminal-backed agent stores
	// the materialized or uploaded path as a bare line for a pasted image) is
	// still a reference. Only accepted when the message actually had files,
	// which is the caller's condition.
	if strings.HasPrefix(l, "@file:") {
		return true
	}
	if strings.HasPrefix(l, "@\"") && strings.HasSuffix(l, "\"") && len(l) >= 4 {
		return true
	}
	if strings.HasPrefix(l, "@'") && strings.HasSuffix(l, "'") && len(l) >= 4 {
		return true
	}
	if strings.HasPrefix(l, "@") && strings.ContainsAny(l, "/\\") && !strings.ContainsAny(l, " \t") {
		return true
	}
	if isAbsoluteRefPath(l) {
		return true
	}
	return false
}

// stripAttachmentRefLines removes the reference lines an adapter appended from
// the text the transcript shows, so a message sent with a file reads as the
// person's words with the file beside them rather than as a path in the prose.
func stripAttachmentRefLines(text string, atts []core.Attachment) string {
	if len(atts) == 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		if attachmentRefLine(line, atts) {
			changed = true
			continue
		}
		kept = append(kept, line)
	}
	if !changed {
		return text
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// messageMatchesSent reports whether e is the runtime's copy of sent: the
// message's own words, once attachment references are set aside.
func messageMatchesSent(e core.Event, sent *core.Event) bool {
	if sent == nil || e.Role != core.RoleUser || e.Kind != core.EventMessage {
		return false
	}
	want := normalizeMessageText(sent.Text)
	got := normalizeMessageText(e.Text)
	if want == got {
		return true
	}
	if len(sent.Attachments) == 0 {
		return false
	}
	// The adapter appended the file references to the prompt text, so the
	// stored copy is the words plus those lines.
	if normalizeMessageText(stripAttachmentRefLines(e.Text, sent.Attachments)) == want {
		return true
	}
	// Hermes replaces an attachment-only prompt with a short bracketed
	// sentence naming the images, which is the same message with its words
	// synthesised.
	if want == "" && isSynthesisedAttachmentText(got) {
		return true
	}
	return false
}

// isSynthesisedAttachmentText reports whether text is the placeholder a
// runtime writes for a prompt that was only attachments.
func isSynthesisedAttachmentText(text string) bool {
	for _, prefix := range []string{"[User attached image:", "[User attached images:", "[image]", "[file]"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// countSentRows counts the rows in events that are the same message as sent.
func countSentRows(events []core.Event, sent *core.Event) int {
	n := 0
	for i := range events {
		if messageMatchesSent(events[i], sent) {
			n++
		}
	}
	return n
}

// findSentEvent returns the runtime's copy of sent in events, or nil. It looks
// at the newest rows first: the echo is always about the last message sent.
// baseline is how many matching rows the conversation already held when the
// message was sent, so a repeated prompt needs one more row than that.
func findSentEvent(events []core.Event, sent *core.Event, baseline int) *core.Event {
	if sent == nil {
		return nil
	}
	seen := 0
	for i := len(events) - 1; i >= 0; i-- {
		if messageMatchesSent(events[i], sent) {
			seen++
			if seen > baseline {
				return &events[i]
			}
		}
	}
	return nil
}

// sentPresent reports whether the runtime's copy of sent is already in events.
func sentPresent(events []core.Event, sent *core.Event) bool {
	return findSentEvent(events, sent, 0) != nil
}

// sentBaseline counts the rows a new send would look like before it is sent,
// so its own echo is only matched against a row that arrived after it. A
// background session has no live transcript, so its reading cache is consulted:
// that is the only view of its rows this window has.
func (a *App) sentBaseline(k core.SessionKey, sent *core.Event) int {
	if sent == nil {
		return 0
	}
	if a.hasSel.Get() && a.selected.Peek() == k {
		return countSentRows(a.transcript.Peek(), sent)
	}
	if cached, ok := a.transcriptCache[k]; ok {
		return countSentRows(cached.events, sent)
	}
	return 0
}

// adoptSentEvent folds the sent message's own record into the runtime's copy:
// the attachments the runtime did not store (terminal-backed agents only keep
// the path in the text) and the text without the reference lines. It reports
// whether the copy was found.
func adoptSentEvent(events []core.Event, sent *core.Event, baseline int) bool {
	e := findSentEvent(events, sent, baseline)
	if e == nil {
		return false
	}
	if len(sent.Attachments) > 0 {
		e.Attachments = mergeSentAttachments(e.Attachments, sent.Attachments)
		e.Text = stripAttachmentRefLines(e.Text, sent.Attachments)
	}
	return true
}

// mergeSentAttachments folds the local copy of the attachments this window
// sent into the runtime's row: the bytes stay available for preview even when
// the runtime stored only its own path or URL (which may not be readable here),
// and rows of a runtime that stores no attachments appear as the local ones.
func mergeSentAttachments(runtime, sent []core.Attachment) []core.Attachment {
	if len(sent) == 0 {
		return runtime
	}
	if len(runtime) == 0 {
		return copyAttachments(sent)
	}
	out := copyAttachments(runtime)
	used := make([]bool, len(sent))
	match := func(r core.Attachment) *core.Attachment {
		for i := range sent {
			if !used[i] && r.ID != "" && sent[i].ID == r.ID {
				used[i] = true
				return &sent[i]
			}
		}
		for i := range sent {
			if !used[i] && r.Name != "" && sent[i].Name == r.Name {
				used[i] = true
				return &sent[i]
			}
		}
		for i := range sent {
			if !used[i] && r.Size > 0 && sent[i].Size == r.Size {
				used[i] = true
				return &sent[i]
			}
		}
		for i := range sent {
			if !used[i] {
				used[i] = true
				return &sent[i]
			}
		}
		return nil
	}
	for i := range out {
		r := &out[i]
		local := match(*r)
		if local == nil {
			continue
		}
		if len(local.Data) > 0 && len(r.Data) == 0 {
			r.Data = local.Data
		}
		if local.Path != "" && (r.Path == "" || localFileExists(local.Path)) {
			// Prefer the copy the person picked when it still exists here; the
			// runtime's path may be a remote upload staging path.
			r.Path = local.Path
		}
		if r.URL == "" {
			r.URL = local.URL
		}
		if r.MIME == "" {
			r.MIME = local.MIME
		}
		if r.Name == "" {
			r.Name = local.Name
		}
		if r.Size == 0 {
			r.Size = local.Size
		}
		if r.Kind == "" {
			r.Kind = local.Kind
		}
		if !r.IsImage() && local.IsImage() && local.Kind != "" {
			r.Kind = core.AttachmentImage
		}
		if r.Width == 0 && local.Width > 0 {
			r.Width = local.Width
		}
		if r.Height == 0 && local.Height > 0 {
			r.Height = local.Height
		}
	}
	// A runtime that kept fewer rows than were sent still shows all of them.
	for i := range sent {
		if !used[i] {
			out = append(out, sent[i])
		}
	}
	return out
}

func localFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// sentReadKind says what a read can tell us about a message that is not in it.
type sentReadKind uint8

const (
	// sentReadRows is a read that reports messages as rows: a missing message
	// may still arrive, so only repeated reads settle it.
	sentReadRows sentReadKind = iota
	// sentReadScreen is a read that reports a pane screen rather than rows: the
	// runtime never reports a message row, so the first read settles it.
	sentReadScreen
)

func classifySentRead(events []core.Event) sentReadKind {
	for _, e := range events {
		switch e.Kind {
		case core.EventMessage:
			return sentReadRows
		case core.EventScreen:
			return sentReadScreen
		}
	}
	return sentReadRows
}

// noteSent records the message this window just submitted, together with how
// many rows the conversation already had that look like it. That baseline is
// read once, before the send, and never again: a read that lands while the
// transport is still in flight would otherwise count the runtime's own copy
// into it and make the echo unmatchable.
func (a *App) noteSent(k core.SessionKey, sent *core.Event) {
	if a.sentMeta == nil {
		a.sentMeta = map[core.SessionKey]sentMeta{}
	}
	a.sentMeta[k] = sentMeta{baseline: a.sentBaseline(k, sent)}
}

// markSentAccepted notes the moment the transport took the message. From here
// on a read that does not contain it may retire the echo.
func (a *App) markSentAccepted(k core.SessionKey) {
	if a.sentMeta == nil {
		a.sentMeta = map[core.SessionKey]sentMeta{}
	}
	meta := a.sentMeta[k]
	meta.accepted = time.Now()
	a.sentMeta[k] = meta
}

// settleSent decides whether the echo of session k still belongs on screen
// after a read returned events. It returns true when the echo was dropped.
func (a *App) settleSent(k core.SessionKey, events []core.Event) bool {
	sent := a.sent[k]
	if sent == nil {
		return false
	}
	meta := a.sentMeta[k]
	if adoptSentEvent(events, sent, meta.baseline) {
		delete(a.sent, k)
		delete(a.sentMeta, k)
		return true
	}
	if meta.accepted.IsZero() {
		// Still in flight: the transport has not taken it yet, so no read can
		// contain it and none should drop it.
		return false
	}
	meta.reads++
	a.sentMeta[k] = meta

	// A screen-backed runtime reports no message rows at all. One read after
	// acceptance is the whole truth: either the screen shows the prompt (the
	// echo has served its purpose and the screen now says it) or it does not,
	// in which case the echo is not the runtime's record and must not stay
	// pinned at the end.
	if classifySentRead(events) == sentReadScreen {
		delete(a.sent, k)
		delete(a.sentMeta, k)
		return true
	}
	if meta.reads >= sentEchoReads || time.Since(meta.accepted) > sentEchoMaxAge {
		delete(a.sent, k)
		delete(a.sentMeta, k)
		return true
	}
	return false
}

// forgetSent drops the echo of a session, for a connection replacement or a
// message that never left.
func (a *App) forgetSent(k core.SessionKey) {
	if a.sent != nil {
		delete(a.sent, k)
	}
	if a.sentMeta != nil {
		delete(a.sentMeta, k)
	}
}

// attachmentRefFromLine parses one line that an adapter may have appended for
// an attachment: the forms adapter.AttachmentText produces for a terminal-backed
// runtime (a bare absolute path for an image, an @mention for a file) and the
// @file:<ref> form Hermes answers with. It returns the referenced path or name.
//
// A line that is prose is never a reference: the forms are narrow on purpose so
// a sentence that happens to mention a path stays a sentence.
func attachmentRefFromLine(line string) (ref string, ok bool) {
	l := strings.TrimSpace(line)
	if l == "" {
		return "", false
	}
	switch {
	case strings.HasPrefix(l, "@file:"):
		ref = strings.TrimSpace(strings.TrimPrefix(l, "@file:"))
		return ref, ref != ""
	case strings.HasPrefix(l, "@\""):
		if !strings.HasSuffix(l, "\"") || len(l) < 4 {
			return "", false
		}
		ref = strings.TrimSuffix(strings.TrimPrefix(l, "@\""), "\"")
		return ref, ref != ""
	case strings.HasPrefix(l, "@'"):
		if !strings.HasSuffix(l, "'") || len(l) < 4 {
			return "", false
		}
		ref = strings.TrimSuffix(strings.TrimPrefix(l, "@'"), "'")
		return ref, ref != ""
	case strings.HasPrefix(l, "@"):
		ref = strings.TrimPrefix(l, "@")
		// An @mention of one token with a path separator, as the adapter
		// writes it: "@" + a cleaned path. A bare "@name" is left alone
		// because a person may be addressing someone.
		if ref == "" || strings.ContainsAny(ref, " \t") || !strings.ContainsAny(ref, "/\\") {
			return "", false
		}
		return ref, true
	}
	// A bare path on its own line, which is how an image with no quoting
	// hazards is sent. Only an absolute path counts.
	if isAbsoluteRefPath(l) {
		return l, true
	}
	return "", false
}

func isAbsoluteRefPath(s string) bool {
	if strings.ContainsAny(s, " \t") {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "~\\") {
		return true
	}
	// A Windows drive path, e.g. C:\dir\file.png.
	if len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') && (s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') {
		return true
	}
	return false
}

// attachmentFromRef builds the row an inferred reference is drawn as. The file
// is described when it is readable here (a local source); a remote path still
// gets a row named after it, because the path in the prose is not better.
func attachmentFromRef(ref string) core.Attachment {
	name := ref
	if i := strings.LastIndexAny(ref, "/\\"); i >= 0 && i+1 < len(ref) {
		name = ref[i+1:]
	}
	att := core.Attachment{Kind: core.AttachmentFile, Name: name}
	if ext := filepath.Ext(name); imageExtension(ext) {
		att.Kind = core.AttachmentImage
		if att.MIME == "" {
			if m := mime.TypeByExtension(strings.ToLower(ext)); m != "" {
				if i := strings.IndexByte(m, ';'); i >= 0 {
					m = m[:i]
				}
				att.MIME = m
			}
		}
	}
	if isAbsoluteRefPath(ref) {
		att.Path = ref
		if st, err := os.Stat(ref); err == nil && !st.IsDir() {
			att.Size = st.Size()
		}
	}
	return att
}

// splitAttachmentRefs peels the attachment reference lines an adapter appended
// off the end of a user message. It returns the message without them and the
// rows they name. Only trailing reference lines are peeled: the adapters append
// them, and a reference in the middle of a sentence is prose.
func splitAttachmentRefs(text string) (clean string, refs []core.Attachment) {
	if strings.TrimSpace(text) == "" {
		return text, nil
	}
	lines := strings.Split(text, "\n")
	end := len(lines)
	for end > 0 {
		ref, ok := attachmentRefFromLine(lines[end-1])
		if !ok {
			break
		}
		refs = append(refs, attachmentFromRef(ref))
		end--
	}
	if len(refs) == 0 {
		return text, nil
	}
	// Reverse the rows: they were collected from the last line up.
	for i, j := 0, len(refs)-1; i < j; i, j = i+1, j-1 {
		refs[i], refs[j] = refs[j], refs[i]
	}
	clean = strings.TrimRight(strings.Join(lines[:end], "\n"), "\n")
	return strings.TrimSpace(clean), refs
}

// projectAttachmentRefs returns the transcript's events with the attachment
// reference lines an adapter appended set aside:
//
//   - an event the runtime stored with its own attachment rows (Hermes, ACP)
//     keeps those rows and loses only the reference lines naming them;
//   - an event from a terminal-backed runtime, which only stored the path as
//     text, gets rows built from those references, so every agent draws a
//     message with a file the same way: the words, and the file beside them.
//
// The input slice is never modified; a changed copy is returned.
func projectAttachmentRefs(events []core.Event) []core.Event {
	needs := false
	for i := range events {
		e := &events[i]
		if e.Role != core.RoleUser || e.Kind != core.EventMessage {
			continue
		}
		if len(e.Attachments) > 0 {
			if stripAttachmentRefLines(e.Text, e.Attachments) != e.Text {
				needs = true
				break
			}
			continue
		}
		if clean, refs := splitAttachmentRefs(e.Text); len(refs) > 0 && clean != e.Text {
			needs = true
			break
		}
	}
	if !needs {
		return events
	}
	out := make([]core.Event, len(events))
	copy(out, events)
	for i := range out {
		e := &out[i]
		if e.Role != core.RoleUser || e.Kind != core.EventMessage {
			continue
		}
		if len(e.Attachments) > 0 {
			e.Text = stripAttachmentRefLines(e.Text, e.Attachments)
			continue
		}
		if clean, refs := splitAttachmentRefs(e.Text); len(refs) > 0 {
			e.Text = clean
			e.Attachments = refs
		}
	}
	return out
}
