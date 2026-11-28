package store

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vst93/roost/internal/core"
)

var (
	ErrQueueEditText    = errors.New("queued text must be nonblank valid UTF-8")
	ErrQueueEditChanged = errors.New("queued item changed")
	ErrQueueEditUnsafe  = errors.New("queue must be paused with no delivery uncertainty")
)

// QueueEditable is deliberately conservative: even a tail item is not editable
// while any delivery or recovery marker belongs to this queue. Pausing is not
// cancellation and cannot turn an uncertain send into an editable draft.
func QueueEditable(s SessionLocal) bool {
	return s.QueuePaused && !s.QueueSending && !s.QueueWait && s.Failed == "" && s.FailErr == ""
}

// ReplaceQueued compares the full ordered snapshot and delivery flags under the
// persistence lock. It never resumes a queue, retires recovery, or touches Draft.
func (l *Local) ReplaceQueued(k core.SessionKey, expected []string, index int, text string) error {
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return ErrQueueEditText
	}
	return l.update(k, func(s *SessionLocal) error {
		if index < 0 || index >= len(expected) || !slices.Equal(s.Queue, expected) {
			return ErrQueueEditChanged
		}
		if !QueueEditable(*s) {
			return ErrQueueEditUnsafe
		}
		s.Queue[index] = text // exact whitespace is the payload
		return nil
	})
}
