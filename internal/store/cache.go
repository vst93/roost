package store

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"sync"
	"time"

	"github.com/vst93/roost/internal/core"
)

// Cache keeps the last seen remote state on disk so a cold start can paint
// the session list, a conversation and a terminal screen before the first
// network round trip finishes. It is deliberately disposable: unlike settings
// and local drafts, a missing, corrupt or old cache is simply ignored and
// rewritten, never reported as a reason to stop the app.
//
// The shape follows the same rules as T3 Code's local environment cache: a
// schema version, one entry per source/session, fingerprints that tie an entry
// to the connection it came from, bounded per-entry bytes, and a small capped
// collection. Every read is only a placeholder until the live response lands,
// so staleness never becomes a second source of truth.
const cacheSchemaVersion = 1

const (
	cacheMaxSourceSessions  = 400
	cacheMaxSourceBytes     = 256 << 10
	cacheMaxTranscripts     = 12
	cacheMaxTranscriptBytes = 192 << 10
	cacheMaxTranscriptNews  = 240
	cacheMaxTerminals       = 8
	cacheMaxTerminalBytes   = 64 << 10
	cacheMaxDocumentBytes   = 4 << 20
)

// CacheSourceEntry is the last session listing of one source.
type CacheSourceEntry struct {
	Fingerprint string         `json:"fingerprint,omitempty"`
	At          time.Time      `json:"at,omitempty"`
	Sessions    []core.Session `json:"sessions,omitempty"`
}

// CacheTranscriptEntry is the last transcript snapshot of one session.
type CacheTranscriptEntry struct {
	Fingerprint string       `json:"fingerprint,omitempty"`
	At          time.Time    `json:"at,omitempty"`
	Events      []core.Event `json:"events,omitempty"`
	More        bool         `json:"more,omitempty"`
	Cursor      string       `json:"cursor,omitempty"`
}

// CacheTerminalEntry is the last painted screen of one terminal pane. It is
// rendered by the same terminal view the live read uses, only marked cached
// until the fresh snapshot and control stream arrive.
type CacheTerminalEntry struct {
	Fingerprint string    `json:"fingerprint,omitempty"`
	At          time.Time `json:"at,omitempty"`
	Target      string    `json:"target,omitempty"`
	Workspace   string    `json:"workspace,omitempty"`
	Tab         string    `json:"tab,omitempty"`
	Text        string    `json:"text,omitempty"`
	ANSI        string    `json:"ansi,omitempty"`
	Truncated   bool      `json:"truncated,omitempty"`
}

type cacheDocument struct {
	Version     int                             `json:"version"`
	Sources     map[string]CacheSourceEntry     `json:"sources,omitempty"`
	Transcripts map[string]CacheTranscriptEntry `json:"transcripts,omitempty"`
	Terminals   map[string]CacheTerminalEntry   `json:"terminals,omitempty"`
}

// Cache is a small on-disk cache in the app's data directory. On the browser
// build the store's data functions map the same path to localStorage.
type Cache struct {
	mu    sync.Mutex
	path  string
	doc   cacheDocument
	dirty bool
}

// OpenCache reads dir/cache.json. A missing, unreadable or malformed cache is
// treated as empty; the next save replaces it.
func OpenCache(dir string) *Cache {
	c := &Cache{path: filepath.Join(dir, "cache.json")}
	raw, err := readData(c.path)
	if err != nil {
		if err != fs.ErrNotExist {
			return c
		}
		return c
	}
	if len(raw) > cacheMaxDocumentBytes*2 {
		return c
	}
	var doc cacheDocument
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Version != cacheSchemaVersion {
		return c
	}
	if doc.Sources == nil {
		doc.Sources = map[string]CacheSourceEntry{}
	}
	if doc.Transcripts == nil {
		doc.Transcripts = map[string]CacheTranscriptEntry{}
	}
	if doc.Terminals == nil {
		doc.Terminals = map[string]CacheTerminalEntry{}
	}
	c.doc = doc
	return c
}

// Path is where the cache file lives.
func (c *Cache) Path() string {
	if c == nil {
		return ""
	}
	return c.path
}

// Dirty reports whether there are changes not yet written.
func (c *Cache) Dirty() bool {
	if c == nil {
		return false
	}
	return c.dirty
}

func (c *Cache) SourceSessions(id core.SourceID, fingerprint string) (CacheSourceEntry, bool) {
	if c == nil {
		return CacheSourceEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.doc.Sources[string(id)]
	if !ok || entry.Fingerprint != fingerprint || len(entry.Sessions) == 0 {
		return CacheSourceEntry{}, false
	}
	entry.Sessions = append([]core.Session(nil), entry.Sessions...)
	return entry, true
}

// PutSourceSessions stores a source's listing (newest first) when it fits the
// cache budget. It reports whether the cache changed.
func (c *Cache) PutSourceSessions(id core.SourceID, fingerprint string, sessions []core.Session) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doc.Sources == nil {
		c.doc.Sources = map[string]CacheSourceEntry{}
	}
	key := string(id)
	if len(sessions) == 0 {
		if _, ok := c.doc.Sources[key]; ok {
			delete(c.doc.Sources, key)
			c.dirty = true
			return true
		}
		return false
	}
	if len(sessions) > cacheMaxSourceSessions {
		sessions = sessions[:cacheMaxSourceSessions]
	}
	trimmed := append([]core.Session(nil), sessions...)
	for len(trimmed) > 0 {
		data, err := json.Marshal(trimmed)
		if err == nil && len(data) <= cacheMaxSourceBytes {
			break
		}
		if len(trimmed) == 1 {
			trimmed = nil
			break
		}
		trimmed = trimmed[:max(1, len(trimmed)*3/4)]
	}
	if len(trimmed) == 0 {
		if _, ok := c.doc.Sources[key]; ok {
			delete(c.doc.Sources, key)
			c.dirty = true
			return true
		}
		return false
	}
	c.doc.Sources[key] = CacheSourceEntry{Fingerprint: fingerprint, At: time.Now(), Sessions: trimmed}
	c.dirty = true
	return true
}

func (c *Cache) Transcript(key, fingerprint string) (CacheTranscriptEntry, bool) {
	if c == nil {
		return CacheTranscriptEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.doc.Transcripts[key]
	if !ok || entry.Fingerprint != fingerprint || len(entry.Events) == 0 {
		return CacheTranscriptEntry{}, false
	}
	entry.Events = append([]core.Event(nil), entry.Events...)
	return entry, true
}

// PutTranscript stores a session's snapshot when it fits the budget. An
// oversized snapshot removes an older cached copy rather than leaving stale
// rows to paint on reopen, as T3 Code does for oversized threads.
func (c *Cache) PutTranscript(key, fingerprint string, events []core.Event, more bool, cursor string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doc.Transcripts == nil {
		c.doc.Transcripts = map[string]CacheTranscriptEntry{}
	}
	trimmed := append([]core.Event(nil), events...)
	if len(trimmed) > cacheMaxTranscriptNews {
		trimmed = trimmed[len(trimmed)-cacheMaxTranscriptNews:]
		more, cursor = false, ""
	}
	fit := false
	for len(trimmed) > 0 {
		data, err := json.Marshal(trimmed)
		if err == nil && len(data) <= cacheMaxTranscriptBytes {
			fit = true
			break
		}
		if len(trimmed) <= 1 {
			break
		}
		trimmed = trimmed[max(1, len(trimmed)/4):]
		more, cursor = false, ""
	}
	if !fit {
		if _, ok := c.doc.Transcripts[key]; ok {
			delete(c.doc.Transcripts, key)
			c.dirty = true
			return true
		}
		return false
	}
	_, existed := c.doc.Transcripts[key]
	c.doc.Transcripts[key] = CacheTranscriptEntry{Fingerprint: fingerprint, At: time.Now(), Events: trimmed, More: more, Cursor: cursor}
	if !existed && len(c.doc.Transcripts) > cacheMaxTranscripts {
		c.dropOldestTranscriptLocked()
	}
	c.dirty = true
	return true
}

func (c *Cache) dropOldestTranscriptLocked() {
	var oldestKey string
	var oldest time.Time
	found := false
	for key, entry := range c.doc.Transcripts {
		if !found || entry.At.Before(oldest) {
			oldestKey, oldest, found = key, entry.At, true
		}
	}
	if found {
		delete(c.doc.Transcripts, oldestKey)
	}
}

func (c *Cache) Terminal(key, fingerprint string) (CacheTerminalEntry, bool) {
	if c == nil {
		return CacheTerminalEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.doc.Terminals[key]
	if !ok || entry.Fingerprint != fingerprint || (entry.Text == "" && entry.ANSI == "") {
		return CacheTerminalEntry{}, false
	}
	return entry, true
}

func (c *Cache) PutTerminal(key, fingerprint string, entry CacheTerminalEntry) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.doc.Terminals == nil {
		c.doc.Terminals = map[string]CacheTerminalEntry{}
	}
	if entry.Text == "" && entry.ANSI == "" {
		if _, ok := c.doc.Terminals[key]; ok {
			delete(c.doc.Terminals, key)
			c.dirty = true
			return true
		}
		return false
	}
	entry.Fingerprint = fingerprint
	if old, ok := c.doc.Terminals[key]; ok && old.Fingerprint == fingerprint &&
		old.Target == entry.Target && old.Workspace == entry.Workspace && old.Tab == entry.Tab &&
		old.Text == entry.Text && old.ANSI == entry.ANSI && old.Truncated == entry.Truncated {
		return false
	}
	entry.At = time.Now()
	data, err := json.Marshal(entry)
	if err != nil || len(data) > cacheMaxTerminalBytes {
		if _, ok := c.doc.Terminals[key]; ok {
			delete(c.doc.Terminals, key)
			c.dirty = true
			return true
		}
		return false
	}
	_, existed := c.doc.Terminals[key]
	c.doc.Terminals[key] = entry
	if !existed && len(c.doc.Terminals) > cacheMaxTerminals {
		var oldestKey string
		var oldest time.Time
		found := false
		for k, e := range c.doc.Terminals {
			if !found || e.At.Before(oldest) {
				oldestKey, oldest, found = k, e.At, true
			}
		}
		if found {
			delete(c.doc.Terminals, oldestKey)
		}
	}
	c.dirty = true
	return true
}

// DeleteTerminal removes one pane's cached screen.
func (c *Cache) DeleteTerminal(key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.doc.Terminals[key]; !ok {
		return false
	}
	delete(c.doc.Terminals, key)
	c.dirty = true
	return true
}

// DeleteTerminalsForSession removes every cached pane screen whose key starts
// with prefix (the source-and-session identity).
func (c *Cache) DeleteTerminalsForSession(prefix string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for key := range c.doc.Terminals {
		if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
			delete(c.doc.Terminals, key)
			changed = true
		}
	}
	if changed {
		c.dirty = true
	}
	return changed
}

// DeleteTranscript removes one cached session snapshot.
func (c *Cache) DeleteTranscript(key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.doc.Transcripts[key]; !ok {
		return false
	}
	delete(c.doc.Transcripts, key)
	c.dirty = true
	return true
}

// Save writes the cache atomically. Only a dirty cache is written; write
// failures are left to the caller (the cache is disposable), and the next
// change tries again.
func (c *Cache) Save() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return nil
	}
	c.doc.Version = cacheSchemaVersion
	data, err := json.Marshal(c.doc)
	if err != nil {
		return err
	}
	for len(data) > cacheMaxDocumentBytes && len(c.doc.Transcripts) > 0 {
		c.dropOldestTranscriptLocked()
		data, err = json.Marshal(c.doc)
		if err != nil {
			return err
		}
	}
	for len(data) > cacheMaxDocumentBytes && len(c.doc.Terminals) > 0 {
		var oldestKey string
		var oldest time.Time
		found := false
		for k, e := range c.doc.Terminals {
			if !found || e.At.Before(oldest) {
				oldestKey, oldest, found = k, e.At, true
			}
		}
		if found {
			delete(c.doc.Terminals, oldestKey)
		}
		data, err = json.Marshal(c.doc)
		if err != nil {
			return err
		}
	}
	if err := writeData(c.path, data); err != nil {
		return err
	}
	c.dirty = false
	return nil
}
