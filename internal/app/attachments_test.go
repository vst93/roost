package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type mediaFixture struct {
	mu        sync.Mutex
	session   core.Session
	events    []core.Event
	requests  []core.SendRequest
	commands  []core.Command
	models    []core.ModelOption
	modelSet  string
	efforts   []core.EffortOption
	effortSet string
	dropEcho  bool
}

func (f *mediaFixture) Close() error { return nil }

func (f *mediaFixture) Caps() core.Cap {
	return core.CapList | core.CapRead | core.CapSend | core.CapAttachments | core.CapCommands | core.CapModelSwitch
}

func (f *mediaFixture) List(context.Context) ([]core.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return []core.Session{f.session}, nil
}

func (f *mediaFixture) Transcript(context.Context, string, int) ([]core.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Event(nil), f.events...), nil
}

func (f *mediaFixture) Send(_ context.Context, req core.SendRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	var echo []core.Attachment
	if !f.dropEcho {
		echo = copyAttachments(req.Attachments)
	}
	f.events = append(f.events, core.Event{
		ID: fmt.Sprintf("u%d", len(f.events)+1), Kind: core.EventMessage, Role: core.RoleUser,
		Text: req.Text, Attachments: echo, At: time.Now(),
	})
	return nil
}

func (f *mediaFixture) Commands(context.Context, core.Session) ([]core.Command, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.Command(nil), f.commands...), nil
}

func (f *mediaFixture) Models(context.Context, core.Session) ([]core.ModelOption, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.ModelOption(nil), f.models...), nil
}

func (f *mediaFixture) SetModel(_ context.Context, session core.Session, modelID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modelSet = modelID
	f.session.Model = modelID
	return nil
}

func (f *mediaFixture) Efforts(context.Context, core.Session) ([]core.EffortOption, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.EffortOption(nil), f.efforts...), nil
}

func (f *mediaFixture) SetEffort(_ context.Context, session core.Session, effortID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.effortSet = effortID
	f.session.ThinkingEffort = effortID
	return nil
}

func mediaPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 30), uint8(y * 30), 180, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mediaApp(t *testing.T, f *mediaFixture) (*App, core.SessionKey, *ui.Tester) {
	t.Helper()
	a := newTestNoSource(t)
	t.Cleanup(a.client.Close)
	a.client.Add(t.Context(), core.Source{ID: "media", Kind: core.KindHermes, Name: "Media"}, func(core.Source) (adapter.Adapter, error) {
		return f, nil
	})
	waitConnState(t, a, "media", client.StateConnected)
	waitSessions(t, a)
	k := core.SessionKey{Source: "media", ID: "one"}
	a.open(k)
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	tt.Frame()
	return a, k, tt
}

func TestTranscriptShowsImageAndFileAttachments(t *testing.T) {
	pngBytes := mediaPNG(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(file, bytes.Repeat([]byte("a"), 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Attachments", Status: core.StatusIdle, Model: "model-a", Writable: true}}
	f.events = []core.Event{{
		ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "look at these",
		Attachments: []core.Attachment{
			{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Size: int64(len(pngBytes)), URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)},
			{Kind: core.AttachmentFile, Name: "report.txt", MIME: "text/plain", Size: 2048, Path: file},
		},
	}}
	a, _, tt := mediaApp(t, f)
	for _, want := range []string{"shot.png", "report.txt", "2.0 KB"} {
		if !tt.HasText(want) {
			t.Fatalf("transcript does not show attachment %q: %v", want, tt.Texts())
		}
	}
	if err := tt.Click(S("attachment.preview") + ": shot.png"); err != nil {
		t.Fatalf("image attachment is not clickable: %v", err)
	}
	tt.Frame()
	if a.attachmentPreview == nil || a.attachmentPreview.Name != "shot.png" {
		t.Fatalf("clicking the image did not open its preview: %+v", a.attachmentPreview)
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, S("attachment.preview")+": shot.png"); !ok {
		t.Fatalf("preview dialog missing: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.attachmentPreview != nil {
		t.Fatal("Escape did not close the image preview")
	}
}

func TestComposerPastesAndSendsAttachments(t *testing.T) {
	pngBytes := mediaPNG(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(file, []byte("# notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Compose", Status: core.StatusIdle, Model: "model-a", Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Command("paste")
	tt.Frame()
	if got := a.attachmentsOf(k); len(got) != 1 || got[0].Kind != core.AttachmentImage || got[0].Name != "pasted-image.png" {
		t.Fatalf("pasted image not attached: %+v", got)
	}
	if !tt.HasText("pasted-image.png") {
		t.Fatalf("composer strip does not show the pasted image: %v", tt.Texts())
	}
	a.addAttachmentPaths(k, []string{file})
	tt.Frame()
	if got := a.attachmentsOf(k); len(got) != 2 || got[1].Name != "notes.md" {
		t.Fatalf("file not attached: %+v", got)
	}
	if send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send")); !ok || send.Disabled {
		t.Fatalf("send should be enabled with only attachments: %+v", send)
	}
	tt.Click(S("composer.send"))
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.requests) == 1
	})
	f.mu.Lock()
	req := f.requests[0]
	f.mu.Unlock()
	if len(req.Attachments) != 2 || req.Attachments[0].Path == "" || req.Attachments[1].Path != file {
		t.Fatalf("sent attachments = %+v", req.Attachments)
	}
	waitForApp(t, a, func() bool { return len(a.attachmentsOf(k)) == 0 })
	// The local echo and the runtime copy both carry the attachments.
	tt.Frame()
	rows, _ := a.transcriptRows()
	found := false
	for _, e := range rows {
		if e.Role == core.RoleUser && len(e.Attachments) == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("transcript has no user event with attachments: %+v", rows)
	}
}

func TestAttachmentButtonAndDropAddFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "picked.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Files", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	old := openAttachmentPicker
	openAttachmentPicker = func(*mygo.Window, string) ([]string, error) { return []string{file}, nil }
	t.Cleanup(func() { openAttachmentPicker = old })
	if err := tt.Click(S("composer.attach")); err != nil {
		t.Fatalf("attach button missing: %v", err)
	}
	waitForApp(t, a, func() bool { return len(a.attachmentsOf(k)) == 1 })
	if got := a.attachmentsOf(k)[0]; got.Name != "picked.txt" || got.Kind != core.AttachmentFile || got.Size != 5 {
		t.Fatalf("picked attachment = %+v", got)
	}
	// A dropped file goes through the same path.
	dropped := filepath.Join(dir, "dropped.bin")
	if err := os.WriteFile(dropped, []byte{1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing before drop")
	}
	tt.DropFiles(ui.Point{X: editor.Bounds.X + editor.Bounds.W/2, Y: editor.Bounds.Y + editor.Bounds.H/2}, dropped)
	tt.Frame()
	if got := a.attachmentsOf(k); len(got) != 2 || got[1].Name != "dropped.bin" {
		t.Fatalf("dropped file not attached: %+v", got)
	}
}

func TestSlashCommandMenuFiltersNormalizesAndCompletes(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Commands", Status: core.StatusIdle, Writable: true, Agent: "claude"},
		commands: []core.Command{
			{Name: "compact", Description: "Compact the conversation", Aliases: []string{"compress"}},
			{Name: "review", Description: "Review current changes"},
		},
	}
	a, _, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.Type("/")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleList, S("command.menu")); !ok {
		t.Fatalf("slash menu did not open: %v", tt.Texts())
	}
	if !tt.HasText("/model") || !tt.HasText("/compact") {
		t.Fatalf("command menu lacks curated/runtime rows: %v", tt.Texts())
	}
	tt.Type("comp")
	tt.Frame()
	if !tt.HasText("Compact the conversation") {
		t.Fatalf("filter did not keep the matching command: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.composer.Get() != "/compact " {
		t.Fatalf("Enter did not complete the command: %q", a.composer.Get())
	}
	if _, open := tt.AccessByRole(ui.RoleList, S("command.menu")); open {
		t.Fatal("menu stayed open after completion")
	}
	// Alias lookup resolves to the canonical name.
	a.composer.Set("/compress")
	a.refresh()
	tt.Frame()
	if !tt.HasText("/compact") {
		t.Fatalf("alias did not find the canonical command: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.composer.Get() != "/compact " {
		t.Fatalf("alias completion = %q", a.composer.Get())
	}
}

func TestModelPickerSwitchesTheSessionModel(t *testing.T) {
	f := &mediaFixture{
		session: core.Session{ID: "one", Source: "media", Title: "Models", Status: core.StatusIdle, Model: "model-a", Writable: true},
		models: []core.ModelOption{
			{ID: "model-a", Name: "Model A", Provider: "acme", Current: true},
			{ID: "model-b", Name: "Model B", Provider: "acme"},
		},
	}
	a, _, tt := mediaApp(t, f)
	route, ok := tt.AccessByRole(ui.RoleButton, S("composer.route")+": model-a")
	if !ok {
		t.Fatalf("route control missing: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: route.Bounds.X + route.Bounds.W/2, Y: route.Bounds.Y + route.Bounds.H/2})
	tt.Frame()
	// The card opens on the session information page; its model row opens the model page.
	if err := tt.Click(S("composer.model") + ": model-a"); err != nil {
		t.Fatalf("click model row: %v", err)
	}
	for i := 0; i < 20 && !tt.HasText("Model B"); i++ {
		waitTickOf(a)
		tt.Frame()
	}
	if !tt.HasText("Model B") {
		t.Fatalf("model picker did not load: %v", tt.Texts())
	}
	if err := tt.Click("Model B"); err != nil {
		t.Fatalf("click model row: %v", err)
	}
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.modelSet == "model-b"
	})
	if err := tt.Click(S("composer.routeBack")); err != nil {
		t.Fatalf("click back: %v", err)
	}
	tt.Frame()
	// The information page already shows the new model.
	if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.model")+": model-b"); !ok {
		t.Errorf("information page did not show the new model: %v", tt.Texts())
	}
}

func TestTranscriptKeepsSentAttachmentsAcrossTerminalStyleRefreshes(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Terminal", Status: core.StatusIdle, Writable: true}, dropEcho: true}
	a, k, tt := mediaApp(t, f)
	a.addAttachmentPaths(k, []string{file})
	a.composer.Set("see file")
	tt.Frame()
	a.send()
	waitForApp(t, a, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.requests) == 1
	})
	waitForApp(t, a, func() bool {
		for _, e := range a.transcript.Get() {
			if e.Role == core.RoleUser && e.Text == "see file" {
				return true
			}
		}
		return false
	})
	// The terminal-backed runtime's own history only knows the path in text;
	// a second read must not lose the attachment row the person sent.
	a.refreshTranscript()
	tt.Frame()
	for i := 0; i < 20; i++ {
		a.drainPending()
		time.Sleep(5 * time.Millisecond)
		tt.Frame()
	}
	for _, e := range a.transcript.Get() {
		if e.Role == core.RoleUser && e.Text == "see file" {
			if len(e.Attachments) != 1 || e.Attachments[0].Name != "note.txt" {
				t.Fatalf("refresh dropped sent attachment: %+v", e)
			}
			return
		}
	}
	t.Fatal("user event disappeared after refresh")
}

// Paste that carries both text and files: the text must still be inserted,
// and the files attached.
func TestPasteTextAndFilesTogether(t *testing.T) {
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Paste", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	os.WriteFile(f1, []byte("one"), 0o600)
	files, _ := transfer.FileData(f1)
	items := append([]transfer.Item{transfer.NewItem(transfer.Bytes(transfer.Text, []byte("hello text")))}, files.Items()...)
	tt.SetClipboardData(transfer.New(items...))
	tt.Command("paste")
	tt.Frame()
	if a.composer.Get() != "hello text" {
		t.Fatalf("text paste lost: %q", a.composer.Get())
	}
	if len(a.attachmentsOf(k)) != 1 {
		t.Fatalf("file paste lost: %+v", a.attachmentsOf(k))
	}
}

// A file manager copies a file's path as text as well as the file list. The
// path must not be pasted into the composer beside the attachment chip.
func TestPasteFilePathsAsTextAreConsumed(t *testing.T) {
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Paste", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	os.WriteFile(f1, []byte("one"), 0o600)
	files, _ := transfer.FileData(f1)
	items := append(files.Items(), transfer.NewItem(transfer.Bytes(transfer.Text, []byte(f1))))
	tt.SetClipboardData(transfer.New(items...))
	tt.Command("paste")
	tt.Frame()
	if a.composer.Get() != "" {
		t.Fatalf("the file path was pasted as text: %q", a.composer.Get())
	}
	if len(a.attachmentsOf(k)) != 1 {
		t.Fatalf("file paste lost: %+v", a.attachmentsOf(k))
	}
}

// A pasted image with words beside it keeps the words: only the references
// themselves are consumed.
func TestPasteImageWithCaptionKeepsTheCaption(t *testing.T) {
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Paste", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.PNG, mediaPNG(t)),
		transfer.Bytes(transfer.Text, []byte("what is this")),
	)))
	tt.Command("paste")
	tt.Frame()
	if a.composer.Get() != "what is this" {
		t.Fatalf("caption lost: %q", a.composer.Get())
	}
	if len(a.attachmentsOf(k)) != 1 {
		t.Fatalf("image paste lost: %+v", a.attachmentsOf(k))
	}
}

// One paste gesture on macOS can arrive twice; the same clipboard content
// within the same moment must attach once.
func TestRepeatedPasteOfSameImageAttachesOnce(t *testing.T) {
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Paste", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, mediaPNG(t)))))
	tt.Command("paste")
	tt.Command("paste")
	tt.Frame()
	if got := a.attachmentsOf(k); len(got) != 1 {
		t.Fatalf("one paste produced %d attachments: %+v", len(got), got)
	}
}

// A copied image file can offer both its file reference and an embedded PNG
// preview; the file reference wins so the image is attached once.
func TestPastedImageFileWithPreviewAttachesOnce(t *testing.T) {
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Paste", Status: core.StatusIdle, Writable: true}}
	a, k, tt := mediaApp(t, f)
	editor, ok := tt.AccessByRole(ui.RoleTextField, S("composer.label"))
	if !ok {
		t.Fatal("composer editor missing")
	}
	tt.ClickAt(ui.Point{X: editor.Bounds.X + 8, Y: editor.Bounds.Y + editor.Bounds.H/2})
	path := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(path, mediaPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := transfer.FileData(path)
	if err != nil {
		t.Fatal(err)
	}
	items := append(files.Items(), transfer.NewItem(transfer.Bytes(transfer.PNG, mediaPNG(t))))
	tt.SetClipboardData(transfer.New(items...))
	tt.Command("paste")
	tt.Frame()
	got := a.attachmentsOf(k)
	if len(got) != 1 {
		t.Fatalf("pasted image file attached %d copies: %+v", len(got), got)
	}
	if got[0].Name != "photo.png" || got[0].Path != path {
		t.Fatalf("attachment = %+v, want the file reference", got[0])
	}
}

// A runtime copy that carries only an unreadable path still renders the image
// this window sent, because the local bytes are folded into its row.
func TestRuntimeAttachmentRowKeepsLocalImageBytes(t *testing.T) {
	png := mediaPNG(t)
	local := core.Attachment{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Size: int64(len(png)), Data: png}
	runtimeRow := core.Attachment{Kind: core.AttachmentImage, Name: "shot.png", Path: "/missing/from/runtime/shot.png"}
	merged := mergeSentAttachments([]core.Attachment{runtimeRow}, []core.Attachment{local})
	if len(merged) != 1 || len(merged[0].Data) == 0 {
		t.Fatalf("merged attachments = %+v", merged)
	}
	a := &App{}
	if _, ok := a.attachmentImage(merged[0], 512); !ok {
		t.Fatal("merged runtime attachment cannot be decoded")
	}
}

// The image preview must settle to a stable frame: no periodic rebuild of
// the overlay restarts its entrance animation while it is open.
func TestAttachmentPreviewFrameIsStable(t *testing.T) {
	png := mediaPNG(t)
	f := &mediaFixture{session: core.Session{ID: "one", Source: "media", Title: "Preview", Status: core.StatusIdle, Writable: true}}
	a, _, _ := mediaApp(t, f)
	att := core.Attachment{Kind: core.AttachmentImage, Name: "shot.png", MIME: "image/png", Size: int64(len(png)), Data: png}
	a.openAttachmentPreview(att)
	tt := ui.NewTester(a.View, 560, 420)
	tt.Frame()
	prev := cloneImage(tt.Image())
	stable := 0
	for i := 0; i < 40 && stable < 14; i++ {
		waitTickOf(a)
		tt.Frame()
		cur := cloneImage(tt.Image())
		if changedRatio(prev, cur, 2) <= 0.001 {
			stable++
		} else {
			stable = 0
		}
		prev = cur
	}
	if stable < 14 {
		t.Fatalf("preview frame never stayed still (last run of identical frames: %d)", stable)
	}
	// A source list refresh bumps the window revision in the background; it
	// must not rebuild the preview or restart its entrance animation.
	before := cloneImage(tt.Image())
	a.refresh()
	tt.Frame()
	tt.Frame()
	after := cloneImage(tt.Image())
	if ratio := changedRatio(before, after, 1); ratio > 0.001 {
		t.Errorf("background refresh moved the preview: %.3f of pixels differ", ratio)
	}
}
