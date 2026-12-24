package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// remoteAttachmentRetry spaces retries after a failed remote read so a
// missing or unreachable path does not fetch on every frame.
const remoteAttachmentRetry = 10 * time.Second

type remoteAttachmentState struct {
	loading bool
	data    []byte
	err     error
	at      time.Time
}

// currentAttachmentSource is the source the visible transcript belongs to.
func (a *App) currentAttachmentSource() core.SourceID {
	if a == nil || a.selected == nil {
		return ""
	}
	if a.hasSel != nil && !a.hasSel.Peek() {
		return ""
	}
	return a.selected.Peek().Source
}

func remoteAttachmentKey(source core.SourceID, path string) string {
	return string(source) + "\x00" + path
}

// remoteAttachmentCacheFile is the local copy of a fetched remote attachment,
// under the app's attachments directory, so reopening the window still shows
// it after the remote upload's staging cleanup.
func (a *App) remoteAttachmentCacheFile(source core.SourceID, path string) string {
	if a == nil || a.settings == nil || a.settings.Path() == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(remoteAttachmentKey(source, path)))
	ext := filepath.Ext(path)
	if len(ext) > 16 || strings.ContainsAny(ext, "/\\\x00") {
		ext = ""
	}
	return filepath.Join(filepath.Dir(a.settings.Path()), "attachments", "remote-"+hex.EncodeToString(sum[:])+ext)
}

func writeRemoteAttachmentCache(path string, data []byte) error {
	if path == "" || len(data) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (a *App) remoteAttachmentFetchable(source core.SourceID) bool {
	if source == "" || a.client == nil {
		return false
	}
	conn, ok := a.client.Conn(source)
	if !ok || conn.Adapter == nil {
		return false
	}
	_, ok = conn.Adapter.(adapter.AttachmentFetcher)
	return ok
}

// remoteAttachmentBytes returns bytes for a path on the runtime's host,
// starting one background fetch on first use. It must not block a frame.
func (a *App) remoteAttachmentBytes(source core.SourceID, path string) ([]byte, bool) {
	if source == "" || path == "" || !isAbsoluteRefPath(path) {
		return nil, false
	}
	key := remoteAttachmentKey(source, path)
	if a.attachmentRemote != nil {
		if st := a.attachmentRemote[key]; st != nil && len(st.data) > 0 {
			return st.data, true
		}
	}
	if local := a.remoteAttachmentCacheFile(source, path); local != "" {
		if data, ok := readAttachmentFile(local); ok {
			return data, true
		}
	}
	if a.attachmentRemote != nil {
		if st := a.attachmentRemote[key]; st != nil {
			if st.loading {
				return nil, false
			}
			if st.err != nil && time.Since(st.at) < remoteAttachmentRetry {
				return nil, false
			}
		}
	}
	if !a.remoteAttachmentFetchable(source) {
		return nil, false
	}
	a.requestRemoteAttachment(source, path, key)
	return nil, false
}

func (a *App) requestRemoteAttachment(source core.SourceID, path, key string) {
	if a.attachmentRemote == nil {
		a.attachmentRemote = map[string]*remoteAttachmentState{}
	}
	if st := a.attachmentRemote[key]; st != nil {
		if st.loading || len(st.data) > 0 {
			return
		}
		if st.err != nil && time.Since(st.at) < remoteAttachmentRetry {
			return
		}
	}
	st := &remoteAttachmentState{loading: true}
	a.attachmentRemote[key] = st
	cl := a.client
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	cacheFile := a.remoteAttachmentCacheFile(source, path)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		data, err := cl.FetchAttachment(reqCtx, source, path, maxAttachmentBytes)
		if err == nil && len(data) > 0 && cacheFile != "" {
			_ = writeRemoteAttachmentCache(cacheFile, data)
		}
		a.update(func() {
			if a.client != cl {
				if a.attachmentRemote != nil {
					delete(a.attachmentRemote, key)
				}
				return
			}
			cur := a.attachmentRemote[key]
			if cur == nil {
				cur = &remoteAttachmentState{}
				a.attachmentRemote[key] = cur
			}
			cur.loading = false
			cur.at = time.Now()
			if err != nil || len(data) == 0 {
				if err == nil {
					err = errors.New("attachment is empty")
				}
				cur.err = err
				return
			}
			cur.data = data
			cur.err = nil
			a.applyRemoteAttachment(source, path, data)
		})
	}()
}

// applyRemoteAttachment folds fetched bytes into the visible transcript row
// and an open preview, so the image appears without remaking the whole page.
func (a *App) applyRemoteAttachment(source core.SourceID, path string, data []byte) {
	mime := http.DetectContentType(data)
	if a.attachmentPreview != nil && a.attachmentPreviewSource == source && a.attachmentPreview.Path == path && len(a.attachmentPreview.Data) == 0 {
		copied := *a.attachmentPreview
		copied.Data = data
		if copied.Size == 0 {
			copied.Size = int64(len(data))
		}
		if copied.MIME == "" {
			copied.MIME = mime
		}
		a.attachmentPreview = &copied
	}
	if a.selected == nil || a.hasSel == nil || !a.hasSel.Peek() || a.selected.Peek().Source != source {
		return
	}
	evs := a.transcript.Peek()
	if len(evs) == 0 {
		return
	}
	changed := false
	out := make([]core.Event, len(evs))
	copy(out, evs)
	for i := range out {
		if len(out[i].Attachments) == 0 {
			continue
		}
		atts := copyAttachments(out[i].Attachments)
		rowChanged := false
		for j := range atts {
			att := &atts[j]
			if att.Path != path || len(att.Data) > 0 {
				continue
			}
			att.Data = data
			if att.Size == 0 {
				att.Size = int64(len(data))
			}
			if att.MIME == "" {
				att.MIME = mime
			}
			rowChanged = true
		}
		if rowChanged {
			out[i].Attachments = atts
			changed = true
		}
	}
	if changed {
		a.transcript.Set(out)
	}
}

// openRemoteAttachment fetches a remote non-image file to its local cache and
// opens that copy with the system handler.
func (a *App) openRemoteAttachment(source core.SourceID, att core.Attachment) {
	path := att.Path
	cl := a.client
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	cacheFile := a.remoteAttachmentCacheFile(source, path)
	openLocal := func(local string) {
		if err := mygo.Shell.OpenPath(local); err != nil {
			a.update(func() {
				a.toastErr(fmt.Sprintf(S("attachment.openFailed"), filepath.Base(path), err))
			})
		}
	}
	go func() {
		if cacheFile != "" {
			if _, err := os.Stat(cacheFile); err == nil {
				openLocal(cacheFile)
				return
			}
		}
		reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		data, err := cl.FetchAttachment(reqCtx, source, path, maxAttachmentBytes)
		if err != nil {
			a.update(func() {
				a.toastErr(fmt.Sprintf(S("attachment.openFailed"), filepath.Base(path), err))
			})
			return
		}
		local := cacheFile
		if local == "" {
			local = filepath.Join(os.TempDir(), fmt.Sprintf("roost-remote-%d%s", time.Now().UnixNano(), filepath.Ext(path)))
		}
		if err := writeRemoteAttachmentCache(local, data); err != nil {
			a.update(func() {
				a.toastErr(fmt.Sprintf(S("attachment.openFailed"), filepath.Base(path), err))
			})
			return
		}
		key := remoteAttachmentKey(source, path)
		a.update(func() {
			if a.client != cl {
				return
			}
			if a.attachmentRemote == nil {
				a.attachmentRemote = map[string]*remoteAttachmentState{}
			}
			a.attachmentRemote[key] = &remoteAttachmentState{data: data, at: time.Now()}
			a.applyRemoteAttachment(source, path, data)
		})
		openLocal(local)
	}()
}
