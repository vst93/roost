package view

import (
	"fmt"
	"strconv"
)

// Tokens is a token count as a person reads it: exact below a thousand, and one
// decimal place above it, because the difference between 12,431 and 12,000 is
// not a difference anyone acts on.
//
// The raw number is still what a tooltip shows and what a screen reader reads;
// this is the number for the row, where three counts of six digits each turn the
// line into arithmetic.
func Tokens(n int) string {
	switch {
	case n < 0:
		return "0"
	case n < 1000:
		return strconv.Itoa(n)
	case n < 1000000:
		return trimZero(float64(n)/1000) + "K"
	case n < 1000000000:
		return trimZero(float64(n)/1000000) + "M"
	default:
		return trimZero(float64(n)/1000000000) + "B"
	}
}

// TokensExact is the same count with every digit, for a tooltip.
func TokensExact(n int) string {
	return strconv.Itoa(n)
}

// trimZero writes one decimal place, and drops it when it is a zero: "12K"
// rather than "12.0K".
func trimZero(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	if len(s) > 2 && s[len(s)-2:] == ".0" {
		return s[:len(s)-2]
	}
	return s
}

// Bytes is a size in bytes as a person reads it, for the same reason.
func Bytes(n int64) string {
	switch {
	case n < 0:
		return "0"
	case n < 1000:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1000*1000:
		return trimZero(float64(n)/1000) + " KB"
	case n < 1000*1000*1000:
		return trimZero(float64(n)/(1000*1000)) + " MB"
	default:
		return trimZero(float64(n)/(1000*1000*1000)) + " GB"
	}
}
