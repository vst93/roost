package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/tasks"
)

// taskFormAttachmentsFrom turns server task attachments into the local draft
// shape the form edits. Existing uploads keep their id so saving preserves
// them; local files added in the form have no id until they are uploaded.
func taskFormAttachmentsFrom(list []tasks.TaskAttachment) []core.Attachment {
	out := make([]core.Attachment, 0, len(list))
	for _, att := range list {
		out = append(out, core.Attachment{
			ID:   att.ID,
			Kind: core.AttachmentKind(att.Kind),
			Name: att.Name,
			MIME: att.MIME,
			Size: att.Size,
			Path: att.Path,
		})
	}
	return out
}

func (a *App) addTaskAttachmentPaths(dst *[]core.Attachment, paths []string) {
	if dst == nil || len(paths) == 0 {
		return
	}
	list := append([]core.Attachment(nil), (*dst)...)
	changed := false
	for _, path := range paths {
		if len(list) >= maxAttachmentCount {
			a.toastErr(fmt.Sprintf(S("attachment.tooMany"), maxAttachmentCount))
			break
		}
		att, err := attachmentFromPath(path)
		if err != nil {
			a.toastErr(fmt.Sprintf(S("attachment.addFailed"), S("tasks.attach"), err))
			continue
		}
		list = append(list, att)
		changed = true
	}
	if changed {
		*dst = list
		a.bump()
	}
}

func (a *App) addTaskClipboardImage(dst *[]core.Attachment, data []byte) bool {
	if dst == nil || len(data) == 0 {
		return false
	}
	if len(data) > maxAttachmentBytes {
		a.toastErr(fmt.Sprintf(S("attachment.tooLarge"), maxAttachmentBytes>>20))
		return false
	}
	list := append([]core.Attachment(nil), (*dst)...)
	if len(list) >= maxAttachmentCount {
		a.toastErr(fmt.Sprintf(S("attachment.tooMany"), maxAttachmentCount))
		return false
	}
	name := a.uniqueAttachmentName(list, "pasted-image.png")
	list = append(list, core.Attachment{
		Kind: core.AttachmentImage,
		Name: name,
		MIME: "image/png",
		Size: int64(len(data)),
		Data: append([]byte(nil), data...),
	})
	*dst = list
	a.bump()
	return true
}

// pasteTaskAttachments attaches clipboard images and files to a task form
// before the editor inserts text, using the same rules as the conversation
// composer: a repeat paste within a short window is one paste, and a file
// copy's path text is consumed only when it names the attached files.
func (a *App) pasteTaskAttachments(dst *[]core.Attachment, text string) bool {
	if dst == nil {
		return false
	}
	c := ui.Current()
	clip := c.Clipboard()
	data := clip.Data(transfer.PNG, transfer.FileList, transfer.URIList, transfer.Text)
	files, filesErr := data.Files()
	png, pngErr := data.Read(transfer.PNG)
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
		before := len(*dst)
		a.addTaskAttachmentPaths(dst, files)
		if len(*dst) > before {
			took = true
			attached = files
		}
	} else if pngErr == nil && len(png) > 0 {
		if a.addTaskClipboardImage(dst, png) {
			took = true
		}
	}
	if !took {
		return false
	}
	return textIsOnlyAttachmentRefs(text, attached)
}

func (a *App) pickTaskAttachments(dst *[]core.Attachment) {
	if dst == nil {
		return
	}
	go func() {
		paths, err := openAttachmentPicker(a.win, S("tasks.attach"))
		a.update(func() {
			if err != nil {
				a.toastErr(fmt.Sprintf(S("attachment.addFailed"), S("tasks.attach"), err))
				return
			}
			a.addTaskAttachmentPaths(dst, paths)
		})
	}()
}

func (a *App) removeTaskAttachment(dst *[]core.Attachment, index int) {
	if dst == nil || index < 0 || index >= len(*dst) {
		return
	}
	next := append([]core.Attachment(nil), (*dst)[:index]...)
	next = append(next, (*dst)[index+1:]...)
	*dst = next
	a.bump()
}

func taskAttachmentDraftSignature(list []core.Attachment) string {
	var b strings.Builder
	for _, att := range list {
		fmt.Fprintf(&b, "%s|%s|%d|%s;", att.Key(), att.Name, att.Size, att.Path)
	}
	return b.String()
}

func (a *App) taskAttachButton(dst *[]core.Attachment, size float32) {
	label := S("tasks.attach")
	if a.phone() {
		button := a.tasksPhonePillButton("paperclip", label, label, size, 12, false)
		button = button.Tooltip(S("tasks.attachHint"))
		button.OnClick(func() { a.pickTaskAttachments(dst) })
		return
	}
	button := ui.ButtonBase().Style(style.Width(size), style.Height(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill), style.Pressed(style.Scale(.94)), ui.Animate(colourTransition())).Label(label).Tooltip(S("tasks.attachHint")).FocusRing(true)
	button.OnClick(func() { a.pickTaskAttachments(dst) })
	button = withGlassMaterial(button, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	button.Children(func() {
		ui.Icon(icon("paperclip")).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Text2))
	})
}

func (a *App) taskAttachmentStrip(dst *[]core.Attachment) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		if dst == nil {
			return ""
		}
		return taskAttachmentDraftSignature(*dst)
	}, func(sig string) {
		if sig == "" || dst == nil {
			return
		}
		list := append([]core.Attachment(nil), (*dst)...)
		strip := ui.Row().Key("task-form-attachments").Style(style.Width(style.Fill), style.Padding(0, Space4, Space4, Space4), style.Gap(Space8), style.Wrap(true), style.Align(style.Center))
		if !ui.Untrack(ui.Current().Preferences).ReduceMotion {
			strip = strip.Style(
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
				style.Enter(style.Opacity(0), style.Y(6)),
			)
		}
		strip.Children(func() {
			for i, att := range list {
				a.taskAttachmentDraftChip(dst, att, i)
			}
		})
	})
}

func (a *App) taskAttachmentDraftChip(dst *[]core.Attachment, att core.Attachment, index int) {
	name := attachmentDisplayName(att)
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
		if entry, ok := a.attachmentImageFor("", att, 256); ok {
			thumb.Children(func() {
				attachmentImageElement(entry).Fit(ui.Cover).Style(style.Width(thumbSize), style.Height(thumbSize))
			})
		} else {
			thumb.Children(func() {
				ui.Icon(icon("file")).Style(style.Width(18), style.Height(18), style.TextColor(a.pal.Text2))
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
		remove.OnClick(func() { a.removeTaskAttachment(dst, index) })
	})
}

func taskAttachmentBytes(att core.Attachment) ([]byte, error) {
	if len(att.Data) > 0 {
		if len(att.Data) > maxAttachmentBytes {
			return nil, fmt.Errorf("file is too large (limit %d MB)", maxAttachmentBytes>>20)
		}
		return att.Data, nil
	}
	if att.Path == "" {
		return nil, fmt.Errorf("no local file to upload")
	}
	data, ok := readAttachmentFile(att.Path)
	if !ok {
		return nil, fmt.Errorf("cannot read file")
	}
	return data, nil
}

// uploadTaskAttachments stages the form's new local files and returns the
// attachment references the task create/update request carries. Existing
// uploads are passed through by id.
func uploadTaskAttachments(ctx context.Context, cl *tasks.Client, list []core.Attachment) ([]tasks.TaskAttachment, error) {
	refs := make([]tasks.TaskAttachment, 0, len(list))
	for _, att := range list {
		if att.ID != "" {
			refs = append(refs, tasks.TaskAttachment{ID: att.ID})
			continue
		}
		data, err := taskAttachmentBytes(att)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", attachmentDisplayName(att), err)
		}
		up, err := cl.UploadTaskAttachment(ctx, attachmentDisplayName(att), data, "")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", attachmentDisplayName(att), err)
		}
		refs = append(refs, tasks.TaskAttachment{ID: up.ID})
	}
	return refs, nil
}

// taskDetailAttachments shows the files attached to a task on its detail page.
func (a *App) taskDetailAttachments(atts []tasks.TaskAttachment) {
	if len(atts) == 0 {
		return
	}
	ui.Column().Style(style.Gap(Space4), style.Width(style.Fill)).Children(func() {
		ui.Text(S("tasks.attachments")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		ui.Row().Style(style.Gap(Space8), style.Wrap(true), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			for _, att := range atts {
				iconName := "file"
				if att.Kind == "image" {
					iconName = "image"
				}
				label := att.Name
				if size := formatAttachmentSize(att.Size); size != "" {
					label += " · " + size
				}
				chip := ui.Row().Style(style.Gap(Space4), style.Align(style.Center), style.Padding(Space4, Space8), style.Radius(RadiusPill), style.Background(a.pal.Elevated)).Label(label)
				chip.Children(func() {
					ui.Icon(icon(iconName)).Style(style.Width(12), style.Height(12), style.TextColor(a.pal.Text2), style.NoShrink(true))
					ui.Text(att.Name).Style(style.FontSize(11), style.TextColor(a.pal.Text), style.MinWidth(0), style.MaxLines(1), style.SingleLine(true), style.Ellipsis("…"))
					if size := formatAttachmentSize(att.Size); size != "" {
						ui.Text(size).Style(style.FontSize(10), style.TextColor(a.pal.Text3), style.NoShrink(true))
					}
				})
			}
		})
	})
}
