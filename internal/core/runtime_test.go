package core

import "testing"

// The four runtimes name the thinking depth four different ways, and the window
// has to show one word a person can compare across them. These cases are the
// spellings actually found in pi session files, Codex rollouts, ACP's
// thought_level option and Hermes' session.info.
func TestParseReasoningReadsEveryRuntimeSpelling(t *testing.T) {
	for _, tc := range []struct {
		in    any
		level string
		raw   string
	}{
		// pi: thinkingLevel on each assistant message.
		{"max", ReasoningMax, "max"},
		{"xhigh", ReasoningXHigh, "xhigh"},
		{"medium", ReasoningMedium, "medium"},
		{"off", ReasoningOff, "off"},
		// Codex: effort in a turn_context row.
		{"high", ReasoningHigh, "high"},
		{"low", ReasoningLow, "low"},
		// ACP: thought_level is a free string from the adapter.
		{"minimal", ReasoningMinimal, "minimal"},
		// Hermes: reasoning_effort is normalised, the wire value is the
		// provider's own word.
		{"none", ReasoningOff, "none"},
		{"extra-high", ReasoningXHigh, "extra-high"},
		// Numbers are token budgets, mapped by the bands providers use.
		{float64(0), ReasoningOff, "0"},
		{float64(1024), ReasoningMinimal, "1024"},
		{float64(2048), ReasoningLow, "2048"},
		{float64(4096), ReasoningMedium, "4096"},
		{float64(16384), ReasoningHigh, "16384"},
		{float64(32768), ReasoningXHigh, "32768"},
		{float64(65536), ReasoningMax, "65536"},
		// A boolean is a provider's on/off, not a depth.
		{false, ReasoningOff, "false"},
		{true, ReasoningHigh, "true"},
		// Nothing at all.
		{nil, "", ""},
		{"", "", ""},
	} {
		got := ParseReasoning(tc.in)
		if got.Level != tc.level || got.Raw != tc.raw {
			t.Errorf("ParseReasoning(%v) = %+v, want level %q raw %q", tc.in, got, tc.level, tc.raw)
		}
	}
}

// A word this build does not know is kept as itself and not promoted to a
// level: guessing would put two different depths under one name.
func TestParseReasoningKeepsAnUnknownWordVerbatim(t *testing.T) {
	got := ParseReasoning("turbo-deep")
	if got.Raw != "turbo-deep" {
		t.Errorf("raw = %q, want the runtime's own word", got.Raw)
	}
	if got.Level != "" {
		t.Errorf("level = %q, want empty for a word this build does not know", got.Level)
	}
}

// ReasoningOf takes the first reading that has anything in it, so an adapter can
// pass every field its protocol might carry without deciding which one wins.
func TestReasoningOfPrefersTheFirstReading(t *testing.T) {
	got := ReasoningOf("", nil, "high", "low")
	if got.Level != ReasoningHigh {
		t.Errorf("level = %q, want %q", got.Level, ReasoningHigh)
	}
	if empty := ReasoningOf(nil, "", nil); empty.Raw != "" {
		t.Errorf("no reading should be empty, got %+v", empty)
	}
}
