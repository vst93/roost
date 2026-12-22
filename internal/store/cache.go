package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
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
// The layout follows Orca's row cache more than a single snapshot: the cache
// directory holds a small index of metadata plus one file per source,
// transcript and terminal screen. Opening the app reads only the index, and a
// conversation or terminal reads its own record when it is opened. Saving
// writes only the changed records, so switching between conversations does not
// re-marshal and rewrite every other cached transcript. Each record is still
// tied to its connection fingerprint, bounded by size, and every read is only
// a placeholder until the live response lands.
const cacheSchemaVersion = 2

const (
	cacheMaxSourceSessions  = 400
	cacheMaxSourceBytes     = 256 << 10
	cacheMaxTranscripts     = 12
	cacheMaxTranscriptBytes = 192 << 10
	cacheMaxTranscriptNews  = 240
	cacheMaxTerminals       = 8
	cacheMaxTerminalBytes   = 64 << 10
	cacheMaxIndexBytes      = 1 << 20
	cacheMaxRecords         = 512
)

const (
	cacheKindSource     = "s"
	cacheKindTranscript = "t"
	cacheKindTerminal   = "l"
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

type cacheIndexRecord struct {
	Kind        string    `json:"kind"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	At          time.Time `json:"at,omitempty"`
	Hash        string    `json:"hash,omitempty"`
}

type cacheIndex struct {
	Version int                         `json:"version"`
	Records map[string]cacheIndexRecord `json:"records,omitempty"`
}

type cachePending struct {
	path string
	data []byte
}

// Cache is a small on-disk cache in the app's data directory. On the browser
// build the store's data functions map the same path to localStorage.
type Cache struct {
	mu         sync.Mutex
	dir        string
	indexPath  string
	index      cacheIndex
	pending    map[string]cachePending
	removed    map[string]bool
	dirtyIndex bool
}

// OpenCache reads dir/cache/index.json. A missing, unreadable or malformed
// index is treated as empty; record files are read lazily by their callers.
func OpenCache(dir string) *Cache {
	cacheDir := filepath.Join(dir, "cache")
	c := &Cache{
		dir:       cacheDir,
		indexPath: filepath.Join(cacheDir, "index.json"),
		index:     cacheIndex{Records: map[string]cacheIndexRecord{}},
		pending:   map[string]cachePending{},
		removed:   map[string]bool{},
	}
	raw, err := readData(c.indexPath)
	if err != nil || len(raw) > cacheMaxIndexBytes {
		return c
	}
	var idx cacheIndex
	if err := json.Unmarshal(raw, &idx); err != nil || idx.Version != cacheSchemaVersion {
		return c
	}
	if idx.Records == nil {
		idx.Records = map[string]cacheIndexRecord{}
	}
	if len(idx.Records) > cacheMaxRecords {
		return c
	}
	for rid, rec := range idx.Records {
		if rec.Kind != cacheKindSource && rec.Kind != cacheKindTranscript && rec.Kind != cacheKindTerminal {
			delete(idx.Records, rid)
			continue
		}
		if _, ok := recordKeyFromID(rid, rec.Kind); !ok {
			delete(idx.Records, rid)
		}
	}
	c.index = idx
	return c
}

// Path is where the cache index lives.
func (c *Cache) Path() string {
	if c == nil {
		return ""
	}
	return c.indexPath
}

// Dirty reports whether there are changes not yet written.
func (c *Cache) Dirty() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dirtyIndex || len(c.pending) > 0 || len(c.removed) > 0
}

func recordID(kind, key string) string {
	return kind + "|" + key
}

func recordKeyFromID(rid, kind string) (string, bool) {
	prefix := kind + "|"
	if !strings.HasPrefix(rid, prefix) {
		return "", false
	}
	return rid[len(prefix):], true
}

func (c *Cache) recordPathLocked(kind, key string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + key))
	return filepath.Join(c.dir, kind+"-"+hex.EncodeToString(sum[:16])+".json")
}

func cacheHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// recordCount reports how many index entries of one kind are present. It is
// used by tests to assert the capped collections without reaching into files.
func (c *Cache) recordCount(kind string) int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, rec := range c.index.Records {
		if rec.Kind == kind {
			n++
		}
	}
	return n
}

func (c *Cache) readRecordLocked(kind, key string) ([]byte, bool) {
	rid := recordID(kind, key)
	if p, ok := c.pending[rid]; ok {
		return p.data, true
	}
	if _, ok := c.index.Records[rid]; !ok {
		return nil, false
	}
	data, err := readData(c.recordPathLocked(kind, key))
	if err != nil {
		c.dropRecordIDLocked(rid, kind)
		return nil, false
	}
	return data, true
}

func (c *Cache) dropRecordIDLocked(rid, kind string) bool {
	if _, ok := c.index.Records[rid]; !ok {
		return false
	}
	key, ok := recordKeyFromID(rid, kind)
	if !ok {
		delete(c.index.Records, rid)
		c.dirtyIndex = true
		return true
	}
	delete(c.index.Records, rid)
	delete(c.pending, rid)
	c.removed[c.recordPathLocked(kind, key)] = true
	c.dirtyIndex = true
	return true
}

func (c *Cache) deleteRecordLocked(kind, key string) bool {
	return c.dropRecordIDLocked(recordID(kind, key), kind)
}

func (c *Cache) putRecordLocked(kind, key string, rec cacheIndexRecord, payload []byte) {
	rid := recordID(kind, key)
	path := c.recordPathLocked(kind, key)
	rec.Kind = kind
	c.index.Records[rid] = rec
	c.pending[rid] = cachePending{path: path, data: payload}
	delete(c.removed, path)
	c.dirtyIndex = true
}

func (c *Cache) evictKindLocked(kind string, limit int) {
	for {
		count := 0
		var oldestRID string
		var oldest time.Time
		for rid, rec := range c.index.Records {
			if rec.Kind != kind {
				continue
			}
			count++
			if oldestRID == "" || rec.At.Before(oldest) {
				oldestRID, oldest = rid, rec.At
			}
		}
		if count <= limit || oldestRID == "" {
			return
		}
		c.dropRecordIDLocked(oldestRID, kind)
	}
}

func (c *Cache) SourceSessions(id core.SourceID, fingerprint string) (CacheSourceEntry, bool) {
	if c == nil {
		return CacheSourceEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := string(id)
	data, ok := c.readRecordLocked(cacheKindSource, key)
	if !ok {
		return CacheSourceEntry{}, false
	}
	var entry CacheSourceEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		c.deleteRecordLocked(cacheKindSource, key)
		return CacheSourceEntry{}, false
	}
	if entry.Fingerprint != fingerprint || len(entry.Sessions) == 0 {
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
	key := string(id)
	if len(sessions) == 0 {
		return c.deleteRecordLocked(cacheKindSource, key)
	}
	if len(sessions) > cacheMaxSourceSessions {
		sessions = sessions[:cacheMaxSourceSessions]
	}
	trimmed := append([]core.Session(nil), sessions...)
	var canonical []byte
	for len(trimmed) > 0 {
		candidate := CacheSourceEntry{Fingerprint: fingerprint, Sessions: trimmed}
		data, err := json.Marshal(candidate)
		if err == nil && len(data) <= cacheMaxSourceBytes {
			canonical = data
			break
		}
		if len(trimmed) == 1 {
			trimmed = nil
			break
		}
		trimmed = trimmed[:max(1, len(trimmed)*3/4)]
	}
	if len(trimmed) == 0 || canonical == nil {
		return c.deleteRecordLocked(cacheKindSource, key)
	}
	rec := cacheIndexRecord{Fingerprint: fingerprint, Hash: cacheHash(canonical)}
	rid := recordID(cacheKindSource, key)
	if old, ok := c.index.Records[rid]; ok && old.Hash == rec.Hash {
		return false
	}
	entry := CacheSourceEntry{Fingerprint: fingerprint, At: time.Now(), Sessions: trimmed}
	payload, err := json.Marshal(entry)
	if err != nil || len(payload) > cacheMaxSourceBytes+512 {
		return c.deleteRecordLocked(cacheKindSource, key)
	}
	rec.At = entry.At
	c.putRecordLocked(cacheKindSource, key, rec, payload)
	return true
}

func (c *Cache) Transcript(key, fingerprint string) (CacheTranscriptEntry, bool) {
	if c == nil {
		return CacheTranscriptEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.readRecordLocked(cacheKindTranscript, key)
	if !ok {
		return CacheTranscriptEntry{}, false
	}
	var entry CacheTranscriptEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		c.deleteRecordLocked(cacheKindTranscript, key)
		return CacheTranscriptEntry{}, false
	}
	if entry.Fingerprint != fingerprint || len(entry.Events) == 0 {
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
	trimmed := append([]core.Event(nil), events...)
	if len(trimmed) > cacheMaxTranscriptNews {
		trimmed = trimmed[len(trimmed)-cacheMaxTranscriptNews:]
		more, cursor = false, ""
	}
	var canonical []byte
	for len(trimmed) > 0 {
		candidate := CacheTranscriptEntry{Fingerprint: fingerprint, Events: trimmed, More: more, Cursor: cursor}
		data, err := json.Marshal(candidate)
		if err == nil && len(data) <= cacheMaxTranscriptBytes {
			canonical = data
			break
		}
		if len(trimmed) <= 1 {
			break
		}
		trimmed = trimmed[max(1, len(trimmed)/4):]
		more, cursor = false, ""
	}
	if len(trimmed) == 0 || canonical == nil {
		return c.deleteRecordLocked(cacheKindTranscript, key)
	}
	rec := cacheIndexRecord{Fingerprint: fingerprint, Hash: cacheHash(canonical)}
	rid := recordID(cacheKindTranscript, key)
	old, existed := c.index.Records[rid]
	if existed && old.Hash == rec.Hash {
		return false
	}
	entry := CacheTranscriptEntry{Fingerprint: fingerprint, At: time.Now(), Events: trimmed, More: more, Cursor: cursor}
	payload, err := json.Marshal(entry)
	if err != nil || len(payload) > cacheMaxTranscriptBytes+512 {
		return c.deleteRecordLocked(cacheKindTranscript, key)
	}
	rec.At = entry.At
	c.putRecordLocked(cacheKindTranscript, key, rec, payload)
	if !existed {
		c.evictKindLocked(cacheKindTranscript, cacheMaxTranscripts)
	}
	return true
}

func (c *Cache) Terminal(key, fingerprint string) (CacheTerminalEntry, bool) {
	if c == nil {
		return CacheTerminalEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.readRecordLocked(cacheKindTerminal, key)
	if !ok {
		return CacheTerminalEntry{}, false
	}
	var entry CacheTerminalEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		c.deleteRecordLocked(cacheKindTerminal, key)
		return CacheTerminalEntry{}, false
	}
	if entry.Fingerprint != fingerprint || (entry.Text == "" && entry.ANSI == "") {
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
	if entry.Text == "" && entry.ANSI == "" {
		return c.deleteRecordLocked(cacheKindTerminal, key)
	}
	entry.Fingerprint = fingerprint
	entry.At = time.Time{}
	canonical, err := json.Marshal(entry)
	if err != nil || len(canonical) > cacheMaxTerminalBytes {
		return c.deleteRecordLocked(cacheKindTerminal, key)
	}
	rec := cacheIndexRecord{Fingerprint: fingerprint, Hash: cacheHash(canonical)}
	rid := recordID(cacheKindTerminal, key)
	old, existed := c.index.Records[rid]
	if existed && old.Hash == rec.Hash {
		return false
	}
	entry.At = time.Now()
	payload, err := json.Marshal(entry)
	if err != nil || len(payload) > cacheMaxTerminalBytes+512 {
		return c.deleteRecordLocked(cacheKindTerminal, key)
	}
	rec.At = entry.At
	c.putRecordLocked(cacheKindTerminal, key, rec, payload)
	if !existed {
		c.evictKindLocked(cacheKindTerminal, cacheMaxTerminals)
	}
	return true
}

// DeleteTerminal removes one pane's cached screen.
func (c *Cache) DeleteTerminal(key string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deleteRecordLocked(cacheKindTerminal, key)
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
	for rid, rec := range c.index.Records {
		if rec.Kind != cacheKindTerminal {
			continue
		}
		key, ok := recordKeyFromID(rid, cacheKindTerminal)
		if !ok || !strings.HasPrefix(key, prefix) {
			continue
		}
		if c.dropRecordIDLocked(rid, cacheKindTerminal) {
			changed = true
		}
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
	return c.deleteRecordLocked(cacheKindTranscript, key)
}

// Save writes changed records and then the cache index. Only changed records
// are written, so one conversation switch touches one small file instead of
// the whole cache; write failures are left to the caller (the cache is
// disposable), and the next change tries again.
func (c *Cache) Save() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirtyIndex && len(c.pending) == 0 && len(c.removed) == 0 {
		return nil
	}
	for _, p := range c.pending {
		if err := writeData(p.path, p.data); err != nil {
			return err
		}
	}
	for path := range c.removed {
		if err := removeData(path); err != nil {
			return err
		}
	}
	if c.dirtyIndex {
		c.index.Version = cacheSchemaVersion
		data, err := json.Marshal(c.index)
		if err != nil {
			return err
		}
		for len(data) > cacheMaxIndexBytes && (c.recordCountLocked(cacheKindTranscript) > 0 || c.recordCountLocked(cacheKindTerminal) > 0) {
			if c.recordCountLocked(cacheKindTranscript) > 0 {
				c.evictOldestKindLocked(cacheKindTranscript)
			} else {
				c.evictOldestKindLocked(cacheKindTerminal)
			}
			data, err = json.Marshal(c.index)
			if err != nil {
				return err
			}
		}
		if err := writeData(c.indexPath, data); err != nil {
			return err
		}
	}
	c.pending = map[string]cachePending{}
	c.removed = map[string]bool{}
	c.dirtyIndex = false
	return nil
}

func (c *Cache) recordCountLocked(kind string) int {
	n := 0
	for _, rec := range c.index.Records {
		if rec.Kind == kind {
			n++
		}
	}
	return n
}

func (c *Cache) evictOldestKindLocked(kind string) {
	var oldestRID string
	var oldest time.Time
	for rid, rec := range c.index.Records {
		if rec.Kind != kind {
			continue
		}
		if oldestRID == "" || rec.At.Before(oldest) {
			oldestRID, oldest = rid, rec.At
		}
	}
	if oldestRID != "" {
		c.dropRecordIDLocked(oldestRID, kind)
	}
}
