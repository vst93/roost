package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/core"
)

// Local is what the person typed and read, per session and per source.
//
// It is keyed by SessionKey rather than by session id: two connections can
// serve the same id, and a draft typed against one of them must never appear
// against the other. That was a real bug in roost's first implementation, and
// the type is shaped to make it impossible rather than to be remembered.
type Local struct {
	mu   sync.Mutex
	path string
	// err seals writes after an unreadable or invalid initial file.
	err error
	// sessions maps "source\x00id" to its state.
	sessions map[string]*SessionLocal
}

// SessionLocal is one session's local state.
type SessionLocal struct {
	// Title is a roost-only display override, never a runtime rename.
	Title string `json:"title,omitempty"`
	// Pinned changes only local ordering within the runtime status group.
	Pinned bool `json:"pinned,omitempty"`
	// Draft is what the person has typed and not sent.
	Draft string `json:"draft,omitempty"`
	// LastSent is the last reply accepted by this session’s transport.
	LastSent string `json:"lastSent,omitempty"`
	// Queue is the replies waiting to be sent, in order.
	Queue []string `json:"queue,omitempty"`
	// Sending is written before transport I/O; a leftover marker requires
	// deliberate recovery, never an automatic retry after restarting.
	QueueSending bool `json:"queueSending,omitempty"`
	QueuePaused  bool `json:"queuePaused,omitempty"`
	// Wait for evidence of the next turn before releasing another item.
	QueueWait bool `json:"queueWait,omitempty"`
	// Failed is the text of a send that failed, kept so it can be retried
	// without retyping.
	Failed string `json:"failed,omitempty"`
	// FailErr is why it failed, shown verbatim.
	FailErr string `json:"failErr,omitempty"`
	// ScrollID is the event at the top of the transcript when the person left,
	// remembered by id rather than by offset so events arriving above it do not
	// move the place they were reading.
	ScrollID string `json:"scrollID,omitempty"`
	// Follow is true when the transcript should follow new events.
	Follow bool `json:"follow,omitempty"`
	// Unread is how many events arrived while the session was not shown.
	Unread int `json:"unread,omitempty"`
}

func key(k core.SessionKey) string { return string(k.Source) + "\x00" + k.ID }

var (
	ErrLocalUnreadable    = errors.New("local state cannot be read")
	ErrLocalInvalid       = errors.New("invalid local state")
	ErrLocalDraftConflict = errors.New("recovered and current drafts differ")
)

// OpenLocal never treats a corrupt/unreadable file as a fresh installation.
// Reading runtime history remains possible, but ALL local writes are sealed
// until an explicit retry validates the file and pauses its recovered queues.
func OpenLocal(dir string) *Local {
	l := &Local{path: filepath.Join(dir, "local.json"), sessions: map[string]*SessionLocal{}}
	raw, err := readLocal(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return l
	}
	if err != nil {
		l.err = err
		return l
	}
	l.sessions = raw
	return l
}

func (l *Local) Err() error   { l.mu.Lock(); defer l.mu.Unlock(); return l.err }
func (l *Local) Path() string { return l.path }

// JSON's last-value-wins duplicate handling is unsafe for queue flags and
// session identities. Reject duplicate fields rather than guess intent.
func localObject(data []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, ErrLocalInvalid
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		t, err = d.Token()
		if err != nil {
			return nil, ErrLocalInvalid
		}
		name, ok := t.(string)
		if !ok {
			return nil, ErrLocalInvalid
		}
		if _, exists := out[name]; exists {
			return nil, ErrLocalInvalid
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, ErrLocalInvalid
		}
		out[name] = v
	}
	if t, err = d.Token(); err != nil || t != json.Delim('}') {
		return nil, ErrLocalInvalid
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrLocalInvalid
	}
	return out, nil
}
func validLocalKey(k core.SessionKey) bool {
	return k.Source != "" && k.ID != "" && !strings.ContainsRune(string(k.Source)+k.ID, 0)
}
func readLocal(path string) (map[string]*SessionLocal, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Join(ErrLocalUnreadable, err)
	}
	entries, err := localObject(data)
	if err != nil {
		return nil, ErrLocalInvalid
	}
	raw := make(map[string]*SessionLocal, len(entries))
	for id, entry := range entries {
		source, session, ok := strings.Cut(id, "\x00")
		if !ok || !validLocalKey(core.SessionKey{Source: core.SourceID(source), ID: session}) {
			return nil, ErrLocalInvalid
		}
		fields, err := localObject(entry)
		if err != nil {
			return nil, ErrLocalInvalid
		}
		seen := map[string]bool{}
		for name, value := range fields {
			lower := strings.ToLower(name)
			if seen[lower] || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return nil, ErrLocalInvalid
			}
			seen[lower] = true
		}
		var st SessionLocal
		d := json.NewDecoder(bytes.NewReader(entry))
		d.DisallowUnknownFields()
		if d.Decode(&st) != nil {
			return nil, ErrLocalInvalid
		}
		if title, err := NormalizeLocalTitle(st.Title); err != nil || title != st.Title {
			return nil, ErrLocalInvalid
		}
		for _, text := range st.Queue {
			if strings.TrimSpace(text) == "" {
				return nil, ErrLocalInvalid
			}
		}
		// Preserve the existing legacy failed-send migration, never clear a
		// different draft or any uncertain sending marker.
		if st.Failed != "" && !st.QueuePaused && !st.QueueSending {
			if len(st.Queue) == 0 || st.Queue[0] != st.Failed {
				st.Queue = append([]string{st.Failed}, st.Queue...)
			}
			if st.Draft == st.Failed {
				st.Draft = ""
			}
			st.QueuePaused = true
		}
		raw[id] = &st
	}
	return raw, nil
}

// RetryLoad is ONLY for a sealed initial read. It never reloads a healthy
// store underneath in-flight sends. A missing repaired file is not consent to
// reset. Conflicting drafts require the person to preserve/resolve them first.
func (l *Local) RetryLoad(k core.SessionKey, draft string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		return nil
	}
	raw, err := readLocal(l.path)
	if err != nil {
		return err
	}
	if draft != "" {
		if !validLocalKey(k) {
			return ErrLocalInvalid
		}
		st := raw[key(k)]
		if st == nil {
			st = &SessionLocal{Follow: true}
			raw[key(k)] = st
		}
		if st.Draft != "" && st.Draft != draft {
			return ErrLocalDraftConflict
		}
		st.Draft = draft
	}
	for _, st := range raw {
		if len(st.Queue) > 0 || st.QueueSending || st.QueueWait {
			st.QueuePaused = true
		}
	}
	data, err := json.Marshal(raw)
	if err == nil {
		err = writeAtomic(l.path, data)
	}
	if err != nil {
		return err
	}
	l.sessions, l.err = raw, nil
	return nil
}

// Get returns a copy of a session's state.
func (l *Local) Get(k core.SessionKey) SessionLocal {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.sessions[key(k)]; ok {
		c := *s
		c.Queue = append([]string(nil), s.Queue...)
		return c
	}
	return SessionLocal{Follow: true}
}

// Update serializes memory and disk changes together. On failure it keeps the
// old state, so a caller can safely leave its composer intact and not send.
func (l *Local) Update(k core.SessionKey, fn func(*SessionLocal)) error {
	return l.update(k, func(s *SessionLocal) error { fn(s); return nil })
}

func (l *Local) update(k core.SessionKey, fn func(*SessionLocal) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return l.err
	}
	if !validLocalKey(k) {
		return ErrLocalInvalid
	}
	id := key(k)
	old, exists := l.sessions[id]
	next := SessionLocal{Follow: true}
	if exists {
		next = *old
		next.Queue = append([]string(nil), old.Queue...)
	}
	if err := fn(&next); err != nil {
		return err
	}
	title, err := NormalizeLocalTitle(next.Title)
	if err != nil {
		return err
	}
	next.Title = title
	l.sessions[id] = &next
	data, err := json.Marshal(l.sessions)
	if err == nil {
		err = writeAtomic(l.path, data)
	}
	if err != nil {
		if exists {
			l.sessions[id] = old
		} else {
			delete(l.sessions, id)
		}
	}
	return err
}

// Forget uses the same ordered persistence boundary as Update.
func (l *Local) Forget(k core.SessionKey) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return l.err
	}
	if !validLocalKey(k) {
		return ErrLocalInvalid
	}
	id := key(k)
	old, exists := l.sessions[id]
	delete(l.sessions, id)
	data, err := json.Marshal(l.sessions)
	if err == nil {
		err = writeAtomic(l.path, data)
	}
	if err != nil && exists {
		l.sessions[id] = old
	}
	return err
}

// All returns every session's state, for the sidebar's draft and queue hints.
func (l *Local) All() map[core.SessionKey]SessionLocal {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[core.SessionKey]SessionLocal, len(l.sessions))
	for k, s := range l.sessions {
		for i := 0; i < len(k); i++ {
			if k[i] == 0 {
				key := core.SessionKey{Source: core.SourceID(k[:i]), ID: k[i+1:]}
				c := *s
				c.Queue = append([]string(nil), s.Queue...)
				out[key] = c
				break
			}
		}
	}
	return out
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "local-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ErrNoSecret is what a missing keychain entry reports.
var ErrNoSecret = errors.New("no secret stored")
