package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	// sessions maps "source\x00id" to its state.
	sessions map[string]*SessionLocal
}

// SessionLocal is one session's local state.
type SessionLocal struct {
	// Pinned changes only local ordering within the runtime status group.
	Pinned bool `json:"pinned,omitempty"`
	// Draft is what the person has typed and not sent.
	Draft string `json:"draft,omitempty"`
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

// OpenLocal reads the local state file at dir/local.json. A missing or corrupt
// file yields an empty state: what is lost there is a draft, not the person's
// configuration, so it must never stop the app from starting.
func OpenLocal(dir string) *Local {
	l := &Local{path: filepath.Join(dir, "local.json"), sessions: map[string]*SessionLocal{}}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return l
	}
	var raw map[string]*SessionLocal
	if json.Unmarshal(data, &raw) == nil && raw != nil {
		l.sessions = raw
		for k, s := range l.sessions {
			if s == nil {
				delete(l.sessions, k)
				continue
			}
			// Upgrade old failed sends to the single queue recovery path.
			if s.Failed != "" && !s.QueuePaused && !s.QueueSending {
				if len(s.Queue) == 0 || s.Queue[0] != s.Failed {
					s.Queue = append([]string{s.Failed}, s.Queue...)
				}
				if s.Draft == s.Failed {
					s.Draft = ""
				}
				s.QueuePaused = true
			}
		}
	}
	return l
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
	l.mu.Lock()
	defer l.mu.Unlock()
	id := key(k)
	old, exists := l.sessions[id]
	next := SessionLocal{Follow: true}
	if exists {
		next = *old
		next.Queue = append([]string(nil), old.Queue...)
	}
	fn(&next)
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
