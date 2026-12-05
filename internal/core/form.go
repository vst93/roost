package core

import (
	"encoding/json"
	"errors"
	"math"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// ParseValue converts a form editor's value to its protocol type. Array
// editors store a JSON string slice so individual option IDs stay unambiguous.
func (q AskQ) ParseValue(text string) (any, error) {
	if q.Multi {
		var options []string
		if text != "" && json.Unmarshal([]byte(text), &options) != nil {
			return nil, errors.New("invalid selection")
		}
		if options == nil {
			options = []string{}
		}
		if (q.MinItems != nil && len(options) < *q.MinItems) || (q.MaxItems != nil && len(options) > *q.MaxItems) {
			return nil, errors.New("select the required number of options")
		}
		seen := map[string]bool{}
		for _, option := range options {
			if !slices.Contains(q.Options, option) || seen[option] {
				return nil, errors.New("invalid selection")
			}
			seen[option] = true
		}
		return options, nil
	}
	if len(q.Options) > 0 && !slices.Contains(q.Options, text) {
		return nil, errors.New("select an option")
	}
	switch q.ValueType {
	case "boolean":
		return strconv.ParseBool(text)
	case "integer":
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil || q.outside(float64(value)) {
			return nil, errors.New("enter an integer within the requested range")
		}
		return value, nil
	case "number":
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || q.outside(value) {
			return nil, errors.New("enter a number within the requested range")
		}
		return value, nil
	default:
		length := utf8.RuneCountInString(text)
		if (q.MinLength != nil && length < *q.MinLength) || (q.MaxLength != nil && length > *q.MaxLength) {
			return nil, errors.New("text is outside the requested length range")
		}
		switch q.Format {
		case "date":
			if _, err := time.Parse(time.DateOnly, text); err != nil {
				return nil, err
			}
		case "date-time":
			if _, err := time.Parse(time.RFC3339, text); err != nil {
				return nil, err
			}
		case "email":
			if addr, err := mail.ParseAddress(text); err != nil || addr.Address != text {
				return nil, errors.New("enter a valid email address")
			}
		case "uri":
			if uri, err := url.Parse(text); err != nil || !uri.IsAbs() {
				return nil, errors.New("enter an absolute URL")
			}
		}
		if strings.TrimSpace(text) == "" && q.ValueType == "" {
			return nil, errors.New("enter an answer")
		}
		return text, nil
	}
}

func (q AskQ) outside(value float64) bool {
	return (q.Minimum != nil && value < *q.Minimum) || (q.Maximum != nil && value > *q.Maximum)
}
