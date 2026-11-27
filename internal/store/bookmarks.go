package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/vst93/roost/internal/core"
)

// Bookmark stores a local reading reference, never a delivery target change.
// Excerpt is only a label; navigation must use Key + Event, never the text.
type Bookmark struct {
	Key     core.SessionKey `json:"session"`
	Event   string          `json:"event"`
	Excerpt string          `json:"excerpt,omitempty"`
	SavedAt time.Time       `json:"savedAt"`
}

type Bookmarks struct {
	mu    sync.Mutex
	path  string
	items []Bookmark
	err   error
}

func OpenBookmarks(dir string) *Bookmarks {
	b := &Bookmarks{path: filepath.Join(dir, "bookmarks.json")}
	data, err := os.ReadFile(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return b
	}
	if err != nil {
		b.err = err
		return b
	}
	var items []Bookmark
	if err = json.Unmarshal(data, &items); err != nil {
		b.err = err
		return b
	}
	seen := map[struct {
		key   core.SessionKey
		event string
	}]bool{}
	for _, v := range items {
		id := struct {
			key   core.SessionKey
			event string
		}{v.Key, v.Event}
		if v.Key.Source == "" || v.Key.ID == "" || v.Event == "" || seen[id] {
			b.err = errors.New("invalid bookmark identity")
			return b
		}
		seen[id] = true
	}
	b.items = items
	return b
}
func (b *Bookmarks) Err() error { b.mu.Lock(); defer b.mu.Unlock(); return b.err }

// All returns an independent inventory, including references to unavailable sources.
func (b *Bookmarks) All() []Bookmark {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.items)
}
func (b *Bookmarks) For(k core.SessionKey) []Bookmark {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []Bookmark
	for _, v := range b.items {
		if v.Key == k {
			out = append(out, v)
		}
	}
	return out
}
func (b *Bookmarks) Has(k core.SessionKey, event string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(b.items, func(v Bookmark) bool { return v.Key == k && v.Event == event })
}

// Set is idempotent: refreshing/repeating Add cannot change a saved label/date.
// A failed write leaves both memory and the original file intact.
func (b *Bookmarks) Set(v Bookmark, present bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	if v.Key.Source == "" || v.Key.ID == "" || v.Event == "" {
		return errors.New("missing bookmark identity")
	}
	next := slices.Clone(b.items)
	i := slices.IndexFunc(next, func(x Bookmark) bool { return x.Key == v.Key && x.Event == v.Event })
	if present {
		if i >= 0 {
			return nil
		}
		next = append(next, v)
	} else {
		if i < 0 {
			return nil
		}
		next = append(next[:i], next[i+1:]...)
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = writeAtomic(b.path, data)
	}
	if err == nil {
		b.items = next
	}
	return err
}
