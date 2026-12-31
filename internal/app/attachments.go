package app

import (
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

type sentAttachmentRecord struct {
	text        string
	attachments []core.Attachment
	at          time.Time
}

const (
	maxAttachmentBytes = 20 << 20
	maxAttachmentCount = 10
	maxImageCache      = 64
)

type attachmentImageEntry struct {
	bitmap *ui.Bitmap
	svg    *ui.SVG
	width  int
	height int
}

// openAttachmentPicker is the native file dialog. It is a package variable so
// a view test can answer it without a native window.
var openAttachmentPicker = func(parent *mygo.Window, title string) ([]string, error) {
	return mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:   parent,
		Title:    title,
		Multiple: true,
	})
}

func (a *App) attachmentsOf(k core.SessionKey) []core.Attachment {
	if a.attachments == nil {
		return nil
	}
	return a.attachments[k]
}

func (a *App) setAttachments(k core.SessionKey, list []core.Attachment) {
	if a.attachments == nil {
		a.attachments = map[core.SessionKey][]core.Attachment{}
	}
	if len(list) == 0 {
		delete(a.attachments, k)
	} else {
		a.attachments[k] = list
	}
	a.refresh()
}

func attachmentSignature(list []core.Attachment) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, att := range list {
		fmt.Fprintf(&b, "%s|%s|%d|%s;", att.Key(), att.Name, att.Size, att.Path)
	}
	return b.String()
}

func copyAttachments(list []core.Attachment) []core.Attachment {
	if len(list) == 0 {
		return nil
	}
	out := make([]core.Attachment, len(list))
	copy(out, list)
	return out
}

func imageExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".avif", ".heic":
		return true
	}
	return false
}

func attachmentFromPath(path string) (core.Attachment, error) {
	st, err := os.Stat(path)
	if err != nil {
		return core.Attachment{}, err
	}
	if st.IsDir() {
		return core.Attachment{}, fmt.Errorf("%s is a folder", filepath.Base(path))
	}
	if st.Size() > maxAttachmentBytes {
		return core.Attachment{}, fmt.Errorf("%s is too large", filepath.Base(path))
	}
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	mimeType := mime.TypeByExtension(strings.ToLower(ext))
	if i := strings.IndexByte(mimeType, ';'); i >= 0 {
		mimeType = mimeType[:i]
	}
	kind := core.AttachmentFile
	if imageExtension(ext) {
		kind = core.AttachmentImage
	}
	if mimeType == "" && kind == core.AttachmentImage {
		mimeType = "image/" + strings.TrimPrefix(strings.ToLower(ext), ".")
		if mimeType == "image/jpg" {
			mimeType = "image/jpeg"
		}
	}
	if mimeType == "" {
		if f, err := os.Open(path); err == nil {
			var head [512]byte
			n, _ := f.Read(head[:])
			f.Close()
			if n > 0 {
				mimeType = http.DetectContentType(head[:n])
				if strings.HasPrefix(mimeType, "image/") {
					kind = core.AttachmentImage
				}
			}
		}
	}
	return core.Attachment{
		Kind: kind,
		Name: name,
		MIME: mimeType,
		Size: st.Size(),
		Path: path,
	}, nil
}

func (a *App) attachmentAllowed(k core.SessionKey) bool {
	if !a.hasSel.Get() || a.selected.Get() != k {
		return false
	}
	if !a.connected(k) || !a.capsOf(k).Has(core.CapSend) {
		a.toastErr(S("composer.readonly"))
		return false
	}
	return true
}

func (a *App) addAttachmentPaths(k core.SessionKey, paths []string) {
	if len(paths) == 0 || !a.attachmentAllowed(k) {
		return
	}
	list := append([]core.Attachment(nil), a.attachmentsOf(k)...)
	changed := false
	for _, path := range paths {
		if len(list) >= maxAttachmentCount {
			a.toastErr(fmt.Sprintf(S("attachment.tooMany"), maxAttachmentCount))
			break
		}
		att, err := attachmentFromPath(path)
		if err != nil {
			a.toastErr(fmt.Sprintf(S("attachment.addFailed"), filepath.Base(path), err))
			continue
		}
		list = append(list, att)
		changed = true
	}
	if changed {
		a.setAttachments(k, list)
	}
}

func (a *App) addClipboardImage(k core.SessionKey, data []byte) bool {
	if !a.attachmentAllowed(k) {
		return false
	}
	if len(data) == 0 {
		return false
	}
	if len(data) > maxAttachmentBytes {
		a.toastErr(fmt.Sprintf(S("attachment.tooLarge"), maxAttachmentBytes>>20))
		return false
	}
	list := append([]core.Attachment(nil), a.attachmentsOf(k)...)
	if len(list) >= maxAttachmentCount {
		a.toastErr(fmt.Sprintf(S("attachment.tooMany"), maxAttachmentCount))
		return false
	}
	name := a.uniqueAttachmentName(list, "pasted-image.png")
	att := core.Attachment{
		Kind: core.AttachmentImage,
		Name: name,
		MIME: "image/png",
		Size: int64(len(data)),
		Data: append([]byte(nil), data...),
	}
	list = append(list, att)
	a.setAttachments(k, list)
	return true
}

func (a *App) uniqueAttachmentName(list []core.Attachment, base string) string {
	used := map[string]bool{}
	for _, att := range list {
		used[att.Name] = true
	}
	if !used[base] {
		return base
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 2; ; n++ {
		name := fmt.Sprintf("%s-%d%s", stem, n, ext)
		if !used[name] {
			return name
		}
	}
}

func (a *App) removeAttachment(k core.SessionKey, index int) {
	list := a.attachmentsOf(k)
	if index < 0 || index >= len(list) {
		return
	}
	next := append([]core.Attachment(nil), list[:index]...)
	next = append(next, list[index+1:]...)
	a.setAttachments(k, next)
}

func (a *App) clearAttachments(k core.SessionKey) {
	if len(a.attachmentsOf(k)) == 0 {
		return
	}
	a.setAttachments(k, nil)
}

// pasteIntoComposer attaches images and files from the clipboard before the
// editor inserts text. Returning true consumes the paste; returning false lets
// the native editor insert the clipboard's text as usual.
//
// A clipboard can carry both: a screenshot copied beside a caption, or a file
// manager's copy that offers its paths as text too. Consuming such a paste
// silently dropped the words, so the text is consumed only when it is nothing
// but the attached references (or empty); anything else is left for the editor.
func (a *App) pasteIntoComposer(k core.SessionKey, text string) bool {
	c := ui.Current()
	clip := c.Clipboard()
	data := clip.Data(transfer.PNG, transfer.FileList, transfer.URIList, transfer.Text)
	files, filesErr := data.Files()
	png, pngErr := data.Read(transfer.PNG)
	// macOS may deliver the same paste twice (menu and key path) and an image
	// file copy carries its icon/preview as PNG beside the file list. Treat a
	// repeat of the same clipboard within a short window as one paste, and
	// prefer the file reference over its embedded preview.
	sigParts := []string{text}
	if filesErr == nil && len(files) > 0 {
		sigParts = append(sigParts, "files", strings.Join(files, "\x00"))
	} else if pngErr == nil && len(png) > 0 {
		sum := sha256.Sum256(png)
		sigParts = append(sigParts, "png", fmt.Sprintf("%x", sum))
	}
	sig := strings.Join(sigParts, "\x01")
	if a.lastPasteSig == sig && time.Since(a.lastPasteAt) < 400*time.Millisecond {
		return true
	}
	a.lastPasteSig, a.lastPasteAt = sig, time.Now()

	var attached []string
	took := false
	if filesErr == nil && len(files) > 0 {
		before := len(a.attachmentsOf(k))
		a.addAttachmentPaths(k, files)
		if len(a.attachmentsOf(k)) > before {
			took = true
			attached = files
		}
	} else if pngErr == nil && len(png) > 0 {
		if a.addClipboardImage(k, png) {
			took = true
		}
	}
	if !took {
		return false
	}
	return textIsOnlyAttachmentRefs(text, attached)
}

// textIsOnlyAttachmentRefs reports whether the clipboard's text is just the
// references of the files being attached: one path (or file URL) per line,
// naming an attached file. Such text would otherwise paste the paths into the
// composer beside the attachment chips.
func textIsOnlyAttachmentRefs(text string, attached []string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	if len(attached) == 0 {
		// An image paste with words beside it: the words are the person's.
		return false
	}
	names := map[string]bool{}
	for _, path := range attached {
		names[path] = true
		names[filepath.Base(path)] = true
		names["file://"+filepath.ToSlash(path)] = true
	}
	lines := 0
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines++
		if !names[line] && !names[unescapeFileURL(line)] {
			return false
		}
	}
	return lines > 0
}

// unescapeFileURL turns a file:// URL into its local path for comparison.
func unescapeFileURL(s string) string {
	if !strings.HasPrefix(s, "file://") {
		return s
	}
	path := strings.TrimPrefix(s, "file://")
	path = strings.TrimPrefix(path, "localhost")
	if u, err := url.PathUnescape(path); err == nil {
		path = u
	}
	// A Windows file URL keeps a leading slash before the drive letter.
	if len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return path
}

func (a *App) pickAttachments(k core.SessionKey) {
	if !a.attachmentAllowed(k) {
		return
	}
	go func() {
		paths, err := openAttachmentPicker(a.win, S("composer.attach"))
		a.update(func() {
			if err != nil {
				a.toastErr(fmt.Sprintf(S("attachment.addFailed"), S("composer.attach"), err))
				return
			}
			a.addAttachmentPaths(k, paths)
		})
	}()
}

func (a *App) attachmentData(att core.Attachment) ([]byte, bool) {
	return a.attachmentDataFor(a.currentAttachmentSource(), att)
}

func (a *App) attachmentDataFor(source core.SourceID, att core.Attachment) ([]byte, bool) {
	if len(att.Data) > 0 {
		return att.Data, true
	}
	if att.Path != "" {
		if data, ok := readAttachmentFile(att.Path); ok {
			return data, true
		}
		if data, ok := a.remoteAttachmentBytes(source, att.Path); ok {
			return data, true
		}
	}
	if data, ok := decodeAttachmentDataURL(att.URL); ok {
		return data, true
	}
	return nil, false
}

func readAttachmentFile(path string) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.IsDir() {
		return nil, false
	}
	data := make([]byte, 0, 64<<10)
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			data = append(data, buf[:n]...)
			if len(data) > maxAttachmentBytes {
				return nil, false
			}
		}
		if err != nil {
			break
		}
	}
	if len(data) > 0 {
		return data, true
	}
	return nil, false
}

func (a *App) attachmentImage(att core.Attachment, maxSide int) (attachmentImageEntry, bool) {
	return a.attachmentImageFor(a.currentAttachmentSource(), att, maxSide)
}

func (a *App) attachmentImageFor(source core.SourceID, att core.Attachment, maxSide int) (attachmentImageEntry, bool) {
	if !att.IsImage() {
		return attachmentImageEntry{}, false
	}
	key := fmt.Sprintf("%s|%s|%d|%d|%s", source, att.Key(), maxSide, att.Size, att.Path)
	if a.attachmentImages != nil {
		if entry, ok := a.attachmentImages[key]; ok {
			return entry, true
		}
	}
	data, ok := a.attachmentDataFor(source, att)
	if !ok || len(data) == 0 {
		return attachmentImageEntry{}, false
	}
	var entry attachmentImageEntry
	if bm, err := ui.DecodeBitmapScaled(data, maxSide); err == nil {
		w, h := bm.Size()
		entry = attachmentImageEntry{bitmap: bm, width: w, height: h}
	} else if img, err := ui.DecodeImage(data); err == nil {
		iw, ih := ui.ImageSize(img)
		entry.width, entry.height = int(iw), int(ih)
		switch x := img.(type) {
		case *ui.Bitmap:
			entry.bitmap = x
		case *ui.SVG:
			entry.svg = x
		default:
			return attachmentImageEntry{}, false
		}
	} else {
		return attachmentImageEntry{}, false
	}
	if a.attachmentImages == nil {
		a.attachmentImages = map[string]attachmentImageEntry{}
	}
	a.attachmentImages[key] = entry
	a.attachmentImageOrder = append(a.attachmentImageOrder, key)
	for len(a.attachmentImageOrder) > maxImageCache {
		old := a.attachmentImageOrder[0]
		a.attachmentImageOrder = a.attachmentImageOrder[1:]
		delete(a.attachmentImages, old)
	}
	return entry, true
}

func attachmentImageElement(entry attachmentImageEntry) *ui.ImageElement {
	if entry.bitmap != nil {
		return ui.Image(entry.bitmap)
	}
	return ui.Image(entry.svg)
}

func (a *App) openAttachmentPreview(att core.Attachment) {
	copied := att
	a.attachmentPreview = &copied
	a.attachmentPreviewSource = a.currentAttachmentSource()
	a.refresh()
}

func (a *App) closeAttachmentPreview() {
	a.attachmentPreview = nil
	a.attachmentPreviewSource = ""
	a.refresh()
}

func (a *App) openAttachment(att core.Attachment) {
	if att.IsImage() {
		a.openAttachmentPreview(att)
		return
	}
	if att.Path != "" {
		if _, err := os.Stat(att.Path); err == nil {
			path := att.Path
			go func() {
				err := mygo.Shell.OpenPath(path)
				if err != nil {
					a.update(func() { a.toastErr(fmt.Sprintf(S("attachment.openFailed"), filepath.Base(path), err)) })
				}
			}()
			return
		}
		if source := a.currentAttachmentSource(); a.remoteAttachmentFetchable(source) {
			a.openRemoteAttachment(source, att)
			return
		}
		path := att.Path
		go func() {
			err := mygo.Shell.OpenPath(path)
			if err != nil {
				a.update(func() { a.toastErr(fmt.Sprintf(S("attachment.openFailed"), filepath.Base(path), err)) })
			}
		}()
		return
	}
	a.openAttachmentPreview(att)
}

func formatAttachmentSize(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		v := float64(n) / 1024
		if v < 10 {
			return fmt.Sprintf("%.1f KB", v)
		}
		return fmt.Sprintf("%.0f KB", v)
	default:
		v := float64(n) / (1024 * 1024)
		if v < 10 {
			return fmt.Sprintf("%.1f MB", v)
		}
		return fmt.Sprintf("%.0f MB", v)
	}
}

func (a *App) composerAttachButton(k core.SessionKey, size float32) {
	label := S("composer.attach")
	button := ui.ButtonBase().Style(style.Width(size), style.Height(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill), style.Pressed(style.Scale(.94)), ui.Animate(colourTransition())).Label(label).Tooltip(S("composer.attachHint")).FocusRing(true)
	button.OnClick(func() { a.pickAttachments(k) })
	button = withGlassMaterial(button, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	button.Children(func() {
		ui.Icon(icon("paperclip")).Style(style.Width(14), style.Height(14), style.TextColor(a.pal.Text2))
	})
}

func (a *App) composerAttachmentStrip(k core.SessionKey) {
	list := a.attachmentsOf(k)
	if len(list) == 0 {
		return
	}
	strip := ui.Row().Key("composer-attachments").Style(style.Width(style.Fill), style.Padding(0, Space4, Space4, Space4), style.Gap(Space8), style.Wrap(true), style.Align(style.Center))
	if !ui.Untrack(ui.Current().Preferences).ReduceMotion {
		strip = strip.Style(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			style.Enter(style.Opacity(0), style.Y(6)),
		)
	}
	strip.Children(func() {
		for i, att := range list {
			a.attachmentChip(k, att, i)
		}
	})
}

func (a *App) attachmentChip(k core.SessionKey, att core.Attachment, index int) {
	name := att.Name
	if name == "" {
		name = S("attachment.file")
	}
	size := formatAttachmentSize(att.Size)
	label := name
	if size != "" {
		label += " · " + size
	}
	chipW, chipH, thumbSize, removeSize := float32(230), float32(48), a.tapSize(40), a.tapSize(22)
	if a.phone() {
		chipW = 320
		chipH = thumbSize + 2*Space4
	}
	chip := ui.Row().Style(style.MaxWidth(chipW), style.Height(chipH), style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl))
	if !reduceMotionNow() {
		chip = chip.Style(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			style.Enter(style.Opacity(0), style.Y(4)),
		)
	}
	chip = chip.Material(a.pal.controlGlass()).Role(ui.RoleGroup).Label(label)
	chip.Children(func() {
		thumb := ui.Box().Style(style.Width(thumbSize), style.Height(thumbSize), style.NoShrink(true), style.Radius(RadiusControl), style.Overflow(style.Clip), style.Background(a.pal.foldedSurface()), style.Align(style.Center), style.Justify(style.Center)).Focusable().Role(ui.RoleButton).Label(S("attachment.preview") + ": " + name).Tooltip(attachmentTooltip(att))
		if entry, ok := a.attachmentImageFor(k.Source, att, 256); ok {
			thumb.Children(func() {
				attachmentImageElement(entry).Fit(ui.Cover).Style(style.Width(thumbSize), style.Height(thumbSize))
			})
		} else {
			thumb.Children(func() {
				ui.Icon(icon("image")).Style(style.Width(18), style.Height(18), style.TextColor(a.pal.Text2))
			})
		}
		thumb.OnClick(func() { a.openAttachment(att) })
		ui.Column().Style(style.MinWidth(0), style.Grow(1), style.Gap(0)).Children(func() {
			ui.Text(name).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
			if size != "" {
				ui.Text(size).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.MaxLines(1))
			}
		})
		remove := bareIconSquare("close", S("attachment.remove")+": "+name, removeSize)
		remove.OnClick(func() { a.removeAttachment(k, index) })
	})
}

func (a *App) eventAttachments(atts []core.Attachment, maxW float32) {
	if len(atts) == 0 {
		return
	}
	var images, files []core.Attachment
	for _, att := range atts {
		if att.IsImage() {
			images = append(images, att)
		} else {
			files = append(files, att)
		}
	}
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(maxW), style.Gap(Space8), style.Align(style.Start)).Children(func() {
		if len(images) > 0 {
			ui.Row().Style(style.Gap(Space8), style.Wrap(true), style.Align(style.Start)).Children(func() {
				for _, att := range images {
					a.transcriptImage(att)
				}
			})
		}
		if len(files) > 0 {
			ui.Column().Style(style.Gap(Space4), style.Width(style.Fill), style.MaxWidth(min(maxW, 320))).Children(func() {
				for _, att := range files {
					a.transcriptFile(att, maxW)
				}
			})
		}
	})
}

func (a *App) transcriptImage(att core.Attachment) {
	name := att.Name
	if name == "" {
		name = S("attachment.image")
	}
	size := formatAttachmentSize(att.Size)
	label := name
	if size != "" {
		label += " · " + size
	}
	const tileW, tileH float32 = 132, 96
	card := ui.Column().Style(style.Width(tileW), style.Gap(Space4)).Children(func() {
		box := ui.Box().Style(style.Width(tileW), style.Height(tileH), style.Radius(RadiusCard), style.Overflow(style.Clip), style.Background(a.pal.foldedSurface()), style.Pressed(style.Scale(.985)), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(S("attachment.preview") + ": " + name).Tooltip(attachmentTooltip(att))
		if entry, ok := a.attachmentImageFor(a.currentAttachmentSource(), att, 512); ok {
			box.Children(func() {
				attachmentImageElement(entry).Fit(ui.Cover).Style(style.Width(tileW), style.Height(tileH))
			})
			box.OnClick(func() { a.openAttachmentPreview(att) })
		} else {
			box.Children(func() {
				ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space4)).Children(func() {
					ui.Icon(icon("image")).Style(style.Width(20), style.Height(20), style.TextColor(a.pal.Text2))
					ui.Text(name).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Ellipsis("…"))
				})
			})
			box.OnClick(func() { a.openAttachment(att) })
		}
		ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Width(tileW)).Children(func() {
			ui.Text(name).Style(style.FontSize(10), style.TextColor(a.pal.Text2), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
			if size != "" {
				ui.Text(size).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.NoShrink(true))
			}
		})
	})
	_ = card
}

func (a *App) transcriptFile(att core.Attachment, maxW float32) {
	name := att.Name
	if name == "" {
		name = S("attachment.file")
	}
	size := formatAttachmentSize(att.Size)
	label := name
	if size != "" {
		label += " · " + size
	}
	outer := ui.Row().Style(style.Width(style.Fill), style.MaxWidth(min(maxW, 320)), style.Gap(Space4), style.Align(style.Center))
	outer.Children(func() {
		row := ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(Space8, Space12), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusControl), style.Hover(style.Background(a.pal.hoverWash())), style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.992)), ui.Animate(colourTransition())).Material(a.pal.controlGlass()).Focusable().Role(ui.RoleButton).Label(label).Tooltip(attachmentTooltip(att))
		row.Children(func() {
			ui.Icon(icon("file")).Style(style.Width(16), style.Height(16), style.TextColor(a.pal.Text2), style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(0)).Children(func() {
				ui.Text(name).Style(style.FontSize(12), style.TextColor(a.pal.Text), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
				if size != "" {
					ui.Text(size).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.MaxLines(1))
				}
			})
		})
		if att.Path != "" || att.IsImage() || len(att.Data) > 0 || att.URL != "" {
			row.OnClick(func() { a.openAttachment(att) })
		}
		save := bareIconSquare("download", S("attachment.save")+": "+name, a.tapSize(28))
		save.OnClick(func() { a.saveAttachment(att, a.currentAttachmentSource()) })
	})
}
func attachmentTooltip(att core.Attachment) string {
	parts := []string{}
	if name := attachmentDisplayName(att); name != "" {
		parts = append(parts, name)
	}
	if kind := attachmentKindLabel(att); kind != "" {
		parts = append(parts, kind)
	}
	if mimeType := attachmentDisplayMIME(att); mimeType != "" {
		parts = append(parts, mimeType)
	}
	if size := formatAttachmentSize(attachmentDisplaySize(att)); size != "" {
		parts = append(parts, size)
	}
	if att.Path != "" {
		parts = append(parts, att.Path)
	}
	return strings.Join(parts, " · ")
}

// previewLayer draws the image/file preview on its own keyed layer, outside
// the revision-driven overlays layer. Source list refreshes bump the window
// revision every few seconds; rebuilding the preview with them restarted its
// entrance animation and made the dialog jitter. Its key changes only when the
// shown attachment (or whether one is open) changes, so the frame stays still
// while the background reloads.
func (a *App) previewLayer() {
	ui.DynamicOn(func() string {
		a.rev.Get()
		if a.attachmentPreview == nil {
			return ""
		}
		att := *a.attachmentPreview
		return fmt.Sprintf("%s|%s|%s|%s|%d|%d", a.attachmentPreviewSource, att.Key(), att.Path, att.Name, att.Size, len(att.Data))
	}, func(sig string) {
		if sig == "" {
			return
		}
		a.attachmentPreviewBody()
	})
}

func (a *App) attachmentPreviewBody() {
	att := a.attachmentPreview
	if att == nil {
		return
	}

	w, h := windowSize()
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			panelW, panelH := min(float32(920), w-2*Space24), min(float32(760), h-2*Space24)
			panel = a.overlaySurface(ui.Column().Style(style.Width(panelW), style.Height(panelH), style.Padding(Space16), style.Gap(Space12), style.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("attachment.preview") + ": " + att.Name).Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					ui.Text(att.Name).Style(style.FontSize(15), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"))
					if size := formatAttachmentSize(att.Size); size != "" {
						ui.Text(size).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.NoShrink(true))
					}
					a.glassIconSquare("close", S("action.dismiss"), a.actionSize()).OnClick(func() { a.closeAttachmentPreview() })
				})
				ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Radius(RadiusCard), style.Overflow(style.Clip), style.Background(a.pal.foldedSurface()), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					if att.IsImage() {
						if entry, ok := a.attachmentImageFor(a.attachmentPreviewSource, *att, 2048); ok {
							attachmentImageElement(entry).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
							return
						}
					}
					ui.Column().Style(style.Gap(Space8), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(icon("file")).Style(style.Width(28), style.Height(28), style.TextColor(a.pal.Text2))
						ui.Text(att.Name).Style(style.FontSize(14), style.TextColor(a.pal.Text), style.MaxLines(2))
						if att.Path != "" {
							ui.Text(att.Path).Style(style.FontSize(11), style.TextColor(a.pal.Text3), style.MaxLines(2)).Selectable()
						}
					})
				})
				a.attachmentInfoCard(*att, a.attachmentPreviewSource)
				a.attachmentActions(*att, a.attachmentPreviewSource)
			})
		})
		close := func() { a.closeAttachmentPreview() }
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}

// materializeAttachments writes in-memory attachments to roost's attachment
// directory before a send. Terminal-backed agents can only read a path, and a
// path also keeps a sent image previewable after the composer is cleared.
func (a *App) materializeAttachments(list []core.Attachment) ([]core.Attachment, error) {
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]core.Attachment, len(list))
	copy(out, list)
	dir := ""
	for i := range out {
		att := &out[i]
		if att.Path != "" || len(att.Data) == 0 {
			continue
		}
		if dir == "" {
			base := "."
			if a.settings != nil {
				base = filepath.Dir(a.settings.Path())
			}
			dir = filepath.Join(base, "attachments")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
		}
		name := filepath.Base(att.Name)
		if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
			name = "attachment"
		}
		if filepath.Ext(name) == "" {
			if ext := extensionForMIME(att.MIME); ext != "" {
				name += ext
			}
		}
		path := filepath.Join(dir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), name))
		if err := os.WriteFile(path, att.Data, 0o600); err != nil {
			return nil, err
		}
		att.Path = path
	}
	return out, nil
}

func extensionForMIME(mimeType string) string {
	switch strings.ToLower(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "application/pdf":
		return ".pdf"
	}
	return ""
}

// rememberSentAttachments keeps the attachment rows of messages this window
// sent so a later transcript refresh from a terminal-backed agent (which only
// stored the file path as text) still draws the files and images the person
// attached. The log is bounded and lives for the run.
func (a *App) rememberSentAttachments(k core.SessionKey, text string, atts []core.Attachment) {
	if len(atts) == 0 {
		return
	}
	if a.sentAttachments == nil {
		a.sentAttachments = map[core.SessionKey][]sentAttachmentRecord{}
	}
	log := append(a.sentAttachments[k], sentAttachmentRecord{text: text, attachments: copyAttachments(atts), at: time.Now()})
	const limit = 32
	if len(log) > limit {
		log = log[len(log)-limit:]
	}
	a.sentAttachments[k] = log
}

// applySentAttachments folds the recorded attachments back onto the runtime's
// copy of a message this window sent. The match is the same one the echo uses
// (see messageMatchesSent): the runtime may have appended the attachment
// references to the prompt text, so the text is compared with those lines set
// aside, and the stored copy has them stripped once the attachment rows carry
// the same fact.
func (a *App) applySentAttachments(k core.SessionKey, events []core.Event) {
	log := a.sentAttachments[k]
	if len(log) == 0 || len(events) == 0 {
		return
	}
	used := map[int]bool{}
	for _, rec := range log {
		sent := &core.Event{Role: core.RoleUser, Kind: core.EventMessage, Text: rec.text, Attachments: rec.attachments}
		for i := len(events) - 1; i >= 0; i-- {
			if used[i] {
				continue
			}
			e := &events[i]
			if !messageMatchesSent(*e, sent) {
				continue
			}
			used[i] = true
			e.Attachments = mergeSentAttachments(e.Attachments, rec.attachments)
			e.Text = stripAttachmentRefLines(e.Text, rec.attachments)
			break
		}
	}
}
