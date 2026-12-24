package store

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrTitle is a name that breaks the one-line rule renames are normalised
// against.
var ErrTitle = errors.New("invalid name")

// NormalizeTitle trims and checks a one-line name: at most 64 characters, no
// control characters. Empty is allowed and means "clear the manual name".
func NormalizeTitle(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", ErrTitle
	}
	for _, r := range text {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", ErrTitle
		}
	}
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > 64 {
		return "", ErrTitle
	}
	return text, nil
}
