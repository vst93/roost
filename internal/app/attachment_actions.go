package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// saveAttachmentCopy is the native export dialog and copy. A package variable
// lets a view test observe the chosen source and destination without opening a
// system dialog; Dialog.SaveCopy itself also uses the system file picker on
// phones.
var saveAttachmentCopy = func(path, name string) (string, error) {
	return mygo.Dialog.SaveCopy(path, name)
}

func attachmentDisplayName(att core.Attachment) string {
	if name := strings.TrimSpace(att.Name); name != "" {
		return name
	}
	if att.Path != "" {
		if base := filepath.Base(att.Path); base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	if att.IsImage() {
		return S("attachment.image")
	}
	return S("attachment.file")
}

func attachmentKindLabel(att core.Attachment) string {
	if att.IsImage() {
		return S("attachment.image")
	}
	return S("attachment.file")
}

func attachmentDisplayMIME(att core.Attachment) string {
	if m := strings.TrimSpace(att.MIME); m != "" {
		return m
	}
	if att.Path != "" {
		if m := mime.TypeByExtension(strings.ToLower(filepath.Ext(att.Path))); m != "" {
			if i := strings.IndexByte(m, ';'); i >= 0 {
				m = m[:i]
			}
			return m
		}
	}
	if strings.HasPrefix(att.URL, "data:") {
		rest := att.URL[5:]
		if i := strings.IndexAny(rest, ";,"); i > 0 {
			return rest[:i]
		}
	}
	if len(att.Data) > 0 {
		return http.DetectContentType(att.Data)
	}
	return ""
}

func attachmentDisplaySize(att core.Attachment) int64 {
	if att.Size > 0 {
		return att.Size
	}
	if len(att.Data) > 0 {
		return int64(len(att.Data))
	}
	if att.Path != "" {
		if st, err := os.Stat(att.Path); err == nil && !st.IsDir() {
			return st.Size()
		}
	}
	return 0
}

func (a *App) attachmentLocation(source core.SourceID, att core.Attachment) string {
	if att.Path != "" {
		if st, err := os.Stat(att.Path); err == nil && !st.IsDir() {
			return S("attachment.local")
		}
		if a.remoteAttachmentFetchable(source) {
			return S("attachment.remote")
		}
	}
	if len(att.Data) > 0 || strings.HasPrefix(att.URL, "data:") {
		return S("attachment.local")
	}
	if source != "" && a.client != nil {
		if conn, ok := a.client.Conn(source); ok {
			s := conn.Source
			if s.Remote || s.Transport != "" || s.ViaHub != "" {
				return S("attachment.remote")
			}
		}
	}
	return S("attachment.local")
}

func decodeAttachmentDataURL(raw string) ([]byte, bool) {
	if !strings.HasPrefix(raw, "data:") {
		return nil, false
	}
	i := strings.Index(raw, ",")
	if i <= 0 {
		return nil, false
	}
	meta := raw[5:i]
	if !strings.HasSuffix(meta, ";base64") {
		return nil, false
	}
	data, err := base64.StdEncoding.DecodeString(raw[i+1:])
	if err != nil {
		return nil, false
	}
	return data, true
}

// attachmentBytesSync resolves attachment contents for an explicit action
// (save or copy). Local files read directly; remote paths fetch through the
// runtime's file channel and fill the same local cache the preview uses.
func (a *App) attachmentBytesSync(source core.SourceID, att core.Attachment) ([]byte, error) {
	if len(att.Data) > 0 {
		return att.Data, nil
	}
	if att.Path != "" {
		if data, ok := readAttachmentFile(att.Path); ok {
			return data, nil
		}
		if cache := a.remoteAttachmentCacheFile(source, att.Path); cache != "" {
			if data, ok := readAttachmentFile(cache); ok {
				return data, nil
			}
		}
		if isAbsoluteRefPath(att.Path) && a.remoteAttachmentFetchable(source) {
			cl := a.client
			ctx := a.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			data, err := cl.FetchAttachment(reqCtx, source, att.Path, maxAttachmentBytes)
			if err != nil {
				return nil, err
			}
			if len(data) == 0 {
				return nil, errors.New(S("attachment.unavailable"))
			}
			if cache := a.remoteAttachmentCacheFile(source, att.Path); cache != "" {
				_ = writeRemoteAttachmentCache(cache, data)
			}
			return data, nil
		}
	}
	if data, ok := decodeAttachmentDataURL(att.URL); ok {
		return data, nil
	}
	return nil, errors.New(S("attachment.unavailable"))
}

func writeAttachmentTempFile(data []byte, name string) (string, error) {
	ext := filepath.Ext(name)
	if len(ext) > 16 || strings.ContainsAny(ext, "/\\\x00") {
		ext = ""
	}
	f, err := os.CreateTemp("", "roost-attachment-*"+ext)
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func (a *App) attachmentFileForSave(source core.SourceID, att core.Attachment) (string, func(), error) {
	name := attachmentDisplayName(att)
	if att.Path != "" {
		if st, err := os.Stat(att.Path); err == nil && !st.IsDir() {
			return att.Path, nil, nil
		}
		if cache := a.remoteAttachmentCacheFile(source, att.Path); cache != "" {
			if st, err := os.Stat(cache); err == nil && !st.IsDir() {
				return cache, nil, nil
			}
		}
	}
	data, err := a.attachmentBytesSync(source, att)
	if err != nil {
		return "", nil, err
	}
	if att.Path != "" && isAbsoluteRefPath(att.Path) && a.remoteAttachmentFetchable(source) {
		if cache := a.remoteAttachmentCacheFile(source, att.Path); cache != "" {
			if err := writeRemoteAttachmentCache(cache, data); err == nil {
				return cache, nil, nil
			}
		}
	}
	tmp, err := writeAttachmentTempFile(data, name)
	if err != nil {
		return "", nil, err
	}
	return tmp, func() { _ = os.Remove(tmp) }, nil
}

func (a *App) saveAttachment(att core.Attachment, source core.SourceID) {
	name := attachmentDisplayName(att)
	go func() {
		local, cleanup, err := a.attachmentFileForSave(source, att)
		if err != nil {
			a.update(func() { a.toastErr(fmt.Sprintf(S("attachment.saveFailed"), name, err)) })
			return
		}
		if cleanup != nil {
			defer cleanup()
		}
		saved, err := saveAttachmentCopy(local, name)
		if err != nil {
			a.update(func() { a.toastErr(fmt.Sprintf(S("attachment.saveFailed"), name, err)) })
			return
		}
		if saved == "" {
			return
		}
		a.update(func() { a.toast(fmt.Sprintf(S("attachment.saved"), name)) })
	}()
}

func imagePNGForClipboard(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty image")
	}
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err == nil {
			return data, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (a *App) writeClipboardImage(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty image")
	}
	payload := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, data)))
	if c := a.viewCtx.Load(); c != nil {
		c.Clipboard().SetData(payload)
		return nil
	}
	ui.Current().Clipboard().SetData(payload)
	return nil
}

func (a *App) copyAttachmentImage(att core.Attachment, source core.SourceID) {
	go func() {
		data, err := a.attachmentBytesSync(source, att)
		if err == nil {
			data, err = imagePNGForClipboard(data)
		}
		if err != nil {
			a.update(func() { a.toastErr(fmt.Sprintf(S("attachment.copyFailed"), err)) })
			return
		}
		pngData := data
		a.update(func() {
			if err := a.writeClipboardImage(pngData); err != nil {
				a.toastErr(fmt.Sprintf(S("attachment.copyFailed"), err))
				return
			}
			a.toast(S("attachment.copied"))
		})
	}()
}

func (a *App) attachmentActions(att core.Attachment, source core.SourceID) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(Space8), style.Wrap(true), style.Justify(style.End), style.Align(style.Center)).Children(func() {
		a.glassWordedButton("download", S("attachment.save"), 12).OnClick(func() { a.saveAttachment(att, source) })
		if att.IsImage() {
			a.glassWordedButton("copy", S("attachment.copyImage"), 12).OnClick(func() { a.copyAttachmentImage(att, source) })
		}
	})
}

func (a *App) attachmentInfoCard(att core.Attachment, source core.SourceID) {
	type infoRow struct {
		label      string
		value      string
		selectable bool
		lines      int
	}
	rows := []infoRow{
		{label: S("attachment.name"), value: attachmentDisplayName(att), lines: 1},
		{label: S("attachment.type"), value: attachmentKindLabel(att), lines: 1},
		{label: S("attachment.size"), value: formatAttachmentSize(attachmentDisplaySize(att)), lines: 1},
		{label: S("attachment.format"), value: attachmentDisplayMIME(att), lines: 1},
		{label: S("attachment.location"), value: a.attachmentLocation(source, att), lines: 1},
	}
	if att.Path != "" {
		rows = append(rows, infoRow{label: S("attachment.path"), value: att.Path, selectable: true, lines: 2})
	}
	card := ui.Column().Style(style.Width(style.Fill), style.Gap(Space4), style.Padding(Space8, Space12), style.Radius(RadiusControl)).Material(a.pal.controlGlass())
	card.Children(func() {
		for _, row := range rows {
			if row.value == "" {
				continue
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space12), style.Align(style.Start)).Children(func() {
				ui.Text(row.label).Style(style.Width(60), style.NoShrink(true), style.FontSize(11), style.TextColor(a.pal.Text3))
				val := withTip(ui.Text(row.value).Style(style.Grow(1), style.MinWidth(0), style.FontSize(11), style.TextColor(a.pal.Text2), style.MaxLines(row.lines)), row.value)
				if row.lines == 1 {
					val = val.Style(style.SingleLine(true), style.Ellipsis("…"))
				}
				if row.selectable {
					val = val.Selectable()
				}
			})
		}
	})
}
