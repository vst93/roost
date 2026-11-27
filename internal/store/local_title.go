package store

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vst93/roost/internal/core"
)

var (
	ErrLocalTitle        = errors.New("invalid local conversation title")
	ErrLocalTitleChanged = errors.New("local conversation title changed")
)

// Empty removes the local override. Titles are short, single-line labels; they
// do not modify the runtime's title, source key or activity timestamp.
func NormalizeLocalTitle(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", ErrLocalTitle
	}
	for _, r := range text {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", ErrLocalTitle
		}
	}
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > 64 {
		return "", ErrLocalTitle
	}
	return text, nil
}

// SetTitle compares the editor's snapshot under the same lock as persistence.
// Concurrent draft/queue changes are preserved; a conflicting title never writes.
func (l *Local) SetTitle(k core.SessionKey, expected, text string) error {
	title, err := NormalizeLocalTitle(text)
	if err != nil {
		return err
	}
	return l.update(k, func(s *SessionLocal) error {
		if s.Title != expected {
			return ErrLocalTitleChanged
		}
		s.Title = title
		return nil
	})
}
