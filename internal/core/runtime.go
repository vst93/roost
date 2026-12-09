package core

import (
	"strconv"
	"strings"
)

// Reasoning is how deep a model is asked to think. Runtimes spell it
// differently ("thought_level" on ACP, "reasoning_effort" on Hermes,
// "thinkingLevel" in a pi session file, "effort" in a Codex rollout), and they
// disagree about the vocabulary: pi offers off/minimal/low/medium/high/xhigh/
// max, Codex reports low/medium/high plus its own words, and a provider may
// send a number of tokens instead of a name.
//
// The window needs one thing from all of them: the depth in words a person can
// compare across sources, plus the runtime's own spelling so nothing is lost.
// So the parsing lives here, once, rather than in each adapter with its own
// guess about which field to read.
type Reasoning struct {
	// Level is the normalised depth: off, minimal, low, medium, high, xhigh,
	// max, or empty when the runtime said nothing.
	Level string
	// Raw is the runtime's own value, kept verbatim for the detail panel.
	Raw string
}

// Reasoning level names, from shallowest to deepest. A runtime that uses a
// different word for one of these is mapped onto it; a word this build does
// not know is kept in Raw and left out of Level rather than invented.
const (
	ReasoningOff     = "off"
	ReasoningMinimal = "minimal"
	ReasoningLow     = "low"
	ReasoningMedium  = "medium"
	ReasoningHigh    = "high"
	ReasoningXHigh   = "xhigh"
	ReasoningMax     = "max"
)

// reasoningAliases maps the words runtimes and providers use onto the seven
// levels. Values are lowercase and trimmed before lookup.
var reasoningAliases = map[string]string{
	"off": ReasoningOff, "none": ReasoningOff, "disabled": ReasoningOff, "false": ReasoningOff,
	"0":       ReasoningOff,
	"minimal": ReasoningMinimal, "min": ReasoningMinimal, "lowest": ReasoningMinimal,
	"low": ReasoningLow, "1": ReasoningLow,
	"medium": ReasoningMedium, "med": ReasoningMedium, "normal": ReasoningMedium,
	"default": ReasoningMedium, "2": ReasoningMedium,
	"high": ReasoningHigh, "3": ReasoningHigh,
	"xhigh": ReasoningXHigh, "extra-high": ReasoningXHigh, "extra high": ReasoningXHigh,
	"very-high": ReasoningXHigh, "very high": ReasoningXHigh, "highest": ReasoningXHigh, "4": ReasoningXHigh,
	"max": ReasoningMax, "maximum": ReasoningMax, "ultra": ReasoningMax,
}

// ParseReasoning normalises one runtime value. Numbers are token budgets, and
// they are mapped by the bands the providers use (1024/2048/4096/8192/16384
// tokens and up), because "8192" and "high" mean the same thing to a person
// choosing how hard the model should think.
func ParseReasoning(v any) Reasoning {
	raw, level := "", ""
	switch x := v.(type) {
	case nil:
		return Reasoning{}
	case string:
		raw = strings.TrimSpace(x)
		level = reasoningAliases[strings.ToLower(raw)]
	case bool:
		if x {
			raw, level = "true", ReasoningHigh
		} else {
			raw, level = "false", ReasoningOff
		}
	case float64:
		raw = trimNumber(x)
		level = reasoningFromBudget(int(x))
	case int:
		raw = trimNumber(float64(x))
		level = reasoningFromBudget(x)
	case int64:
		raw = trimNumber(float64(x))
		level = reasoningFromBudget(int(x))
	}
	if level == "" && raw != "" {
		// An unknown word is still worth showing, but only as itself: a level
		// invented from it would put two different depths under one name.
		level = ""
	}
	return Reasoning{Level: level, Raw: raw}
}

func reasoningFromBudget(tokens int) string {
	switch {
	case tokens <= 0:
		return ReasoningOff
	case tokens <= 1024:
		return ReasoningMinimal
	case tokens <= 2048:
		return ReasoningLow
	case tokens <= 8192:
		return ReasoningMedium
	case tokens <= 16384:
		return ReasoningHigh
	case tokens <= 32768:
		return ReasoningXHigh
	default:
		return ReasoningMax
	}
}

func trimNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ReasoningOf picks the first non-empty reasoning value out of a set of
// candidates, in the caller's priority order. Adapters call it with the fields
// their protocol may carry, so a runtime that reports the depth in an event
// and again in a snapshot is read the same way in both places.
func ReasoningOf(values ...any) Reasoning {
	for _, v := range values {
		if r := ParseReasoning(v); r.Raw != "" {
			return r
		}
	}
	return Reasoning{}
}
