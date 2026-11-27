package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/vst93/roost/internal/core"
)

// SessionGroup is a local display label. Membership is keyed by both source
// and session, and never modifies runtime sessions or their delivery targets.
// A conversation may belong to multiple groups (tag-style organization).
type SessionGroup struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Members []core.SessionKey `json:"members,omitempty"`
}

func (g SessionGroup) Has(k core.SessionKey) bool { return slices.Contains(g.Members, k) }

type Groups struct {
	mu     sync.Mutex
	path   string
	groups []SessionGroup
	err    error
}

var (
	ErrGroupName      = errors.New("group name must contain 1 to 64 characters")
	ErrGroupDuplicate = errors.New("group name already exists")
	ErrGroupMissing   = errors.New("group no longer exists")
)

func OpenGroups(dir string) *Groups {
	g := &Groups{path: filepath.Join(dir, "groups.json")}
	data, err := os.ReadFile(g.path)
	if errors.Is(err, os.ErrNotExist) {
		return g
	}
	if err != nil {
		g.err = err
		return g
	}
	var groups []SessionGroup
	if err = json.Unmarshal(data, &groups); err != nil {
		g.err = err
		return g
	}
	seen := map[string]bool{}
	for _, group := range groups {
		if group.ID == "" || seen[group.ID] {
			g.err = errors.New("invalid saved group identity")
			return g
		}
		seen[group.ID] = true
		if err := checkGroupName(groups, group.ID, group.Name); err != nil {
			g.err = err
			return g
		}
		members := map[core.SessionKey]bool{}
		for _, k := range group.Members {
			if k.Source == "" || k.ID == "" || members[k] {
				g.err = errors.New("invalid saved group membership")
				return g
			}
			members[k] = true
		}
	}
	g.groups = groups
	return g
}
func (g *Groups) Err() error { g.mu.Lock(); defer g.mu.Unlock(); return g.err }
func cloneGroups(groups []SessionGroup) []SessionGroup {
	out := append([]SessionGroup(nil), groups...)
	for i := range out {
		out[i].Members = append([]core.SessionKey(nil), out[i].Members...)
	}
	return out
}
func (g *Groups) All() []SessionGroup { g.mu.Lock(); defer g.mu.Unlock(); return cloneGroups(g.groups) }

// Every membership/name change is a single atomic write to roost's own file.
// Failure keeps the previous in-memory state and a corrupt file is never reset.
func (g *Groups) change(fn func(*[]SessionGroup) error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.err != nil {
		return g.err
	}
	next := cloneGroups(g.groups)
	if err := fn(&next); err != nil {
		return err
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = writeAtomic(g.path, data)
	}
	if err == nil {
		g.groups = next
	}
	return err
}
func checkGroupName(groups []SessionGroup, id, name string) error {
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return ErrGroupName
	}
	for _, g := range groups {
		if g.ID != id && strings.EqualFold(g.Name, name) {
			return ErrGroupDuplicate
		}
	}
	return nil
}
func (g *Groups) Create(name string) (string, error) {
	name = strings.TrimSpace(name)
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	id := "g" + hex.EncodeToString(random[:])
	err := g.change(func(groups *[]SessionGroup) error {
		if err := checkGroupName(*groups, "", name); err != nil {
			return err
		}
		*groups = append(*groups, SessionGroup{ID: id, Name: name})
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}
func (g *Groups) Rename(id, name string) error {
	name = strings.TrimSpace(name)
	return g.change(func(groups *[]SessionGroup) error {
		if err := checkGroupName(*groups, id, name); err != nil {
			return err
		}
		for i := range *groups {
			if (*groups)[i].ID == id {
				(*groups)[i].Name = name
				return nil
			}
		}
		return ErrGroupMissing
	})
}
func (g *Groups) Remove(id string) error {
	return g.change(func(groups *[]SessionGroup) error {
		for i, v := range *groups {
			if v.ID == id {
				*groups = append((*groups)[:i], (*groups)[i+1:]...)
				return nil
			}
		}
		return ErrGroupMissing
	})
}
func (g *Groups) Assign(id string, k core.SessionKey, member bool) error {
	if k.Source == "" || k.ID == "" {
		return errors.New("missing session identity")
	}
	return g.change(func(groups *[]SessionGroup) error {
		for i := range *groups {
			v := &(*groups)[i]
			if v.ID != id {
				continue
			}
			at := slices.Index(v.Members, k)
			if member && at < 0 {
				v.Members = append(v.Members, k)
			} else if !member && at >= 0 {
				v.Members = append(v.Members[:at], v.Members[at+1:]...)
			}
			return nil
		}
		return ErrGroupMissing
	})
}
