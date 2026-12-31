package view

import "testing"

// A token count is abbreviated above a thousand, because three six-digit counts
// on one row is arithmetic rather than information.
func TestTokensAreAbbreviated(t *testing.T) {
	for _, c := range []struct {
		n    int
		want string
	}{
		{0, "0"},
		{7, "7"},
		{999, "999"},
		{1000, "1K"},
		{1240, "1.2K"},
		{12431, "12.4K"},
		{999999, "1000K"},
		{1000000, "1M"},
		{2500000, "2.5M"},
		{1000000000, "1B"},
		{-5, "0"},
	} {
		if got := Tokens(c.n); got != c.want {
			t.Errorf("Tokens(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// The exact count is still available, which is what a tooltip shows.
func TestTokensExactKeepsEveryDigit(t *testing.T) {
	if got := TokensExact(12431); got != "12431" {
		t.Errorf("TokensExact(12431) = %q", got)
	}
}

func TestCostUSDKeepsTinySpendReadable(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want string
	}{
		{0, "$0.00"},
		{-1, "$0.00"},
		{0.0000002, "<$0.000001"},
		{0.000012, "$0.000012"},
		{0.0123, "$0.0123"},
		{1.234, "$1.23"},
	} {
		if got := CostUSD(c.v); got != c.want {
			t.Errorf("CostUSD(%v) = %q, want %q", c.v, got, c.want)
		}
	}
}
