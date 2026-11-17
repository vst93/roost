package main

import "testing"

// TestAgentTagNamesTheAdapterOnScreen is M152-C4's tag rule: a hub that serves
// more than one adapter says which one this window reads, because the two herdr
// runtimes differ by a suffix in their names and by nothing at all in a
// screenshot that does not print the name. The sidebar that says it is hidden on
// a phone (the narrow layout collapses the column), so the header must answer
// "which channel?" on its own (docs/PRINCIPLES.md rule 8).
func TestAgentTagNamesTheAdapterOnScreen(t *testing.T) {
	hubTag := channelLabel(channelHub, "127.0.0.1:7799")
	two := []hubAgent{
		{Name: "herdr", Primary: true, Runtime: "tui"},
		{Name: "herdr-core", Runtime: "core"},
	}
	cases := []struct {
		name    string
		tag     string
		list    []hubAgent
		current string
		want    string
	}{
		{"primary of two", hubTag, two, "", hubTag + agentSeparator + "herdr"},
		{"the other one of two", hubTag, two, "herdr-core", hubTag + agentSeparator + "herdr-core"},
		// One adapter is nothing to choose: a suffix would name a control that
		// does not exist, and the row already says the name.
		{"one adapter", hubTag, two[:1], "", hubTag},
		// A source that is not a hub has no agent list at all.
		{"no list", hubTag, nil, "", hubTag},
		// The web build's first run, before a hub is set: no tag to extend.
		{"no channel", "", two, "", ""},
		// A name the hub listed but the window is not on (a switch in flight)
		// leaves the tag alone rather than guessing which row is meant.
		{"a name that is not listed", hubTag, two, "codex", hubTag},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := agentTag(c.tag, c.list, c.current); got != c.want {
				t.Fatalf("agentTag = %q, want %q", got, c.want)
			}
		})
	}
	// The stacking order: the agent is part of the channel, the verdict is
	// about it, so the suffix comes last ("(no push)", "(offline)").
	if got := pushTag(stateTag(agentTag(hubTag, two, "herdr-core"), connOK), connOK, false); got != hubTag+agentSeparator+"herdr-core"+noPushSuffix {
		t.Fatalf("stacked tag = %q", got)
	}
	if got := stateTag(agentTag(hubTag, two, ""), connUnreachable); got != hubTag+agentSeparator+"herdr"+offlineSuffix {
		t.Fatalf("offline tag = %q", got)
	}
}

// TestHubAgentLabelCarriesTheRuntime pins the row's words: the name the hub
// gave, then the runtime it named, and nothing else. A hub too old to have the
// key, or an adapter that is the only runtime of its kind, keeps the bare name
// — the window must not invent "tui" for hermes.
func TestHubAgentLabelCarriesTheRuntime(t *testing.T) {
	for _, c := range []struct {
		agent hubAgent
		want  string
	}{
		{hubAgent{Name: "herdr", Runtime: "tui"}, "herdr · tui"},
		{hubAgent{Name: "herdr-core", Runtime: "core"}, "herdr-core · core"},
		{hubAgent{Name: "hermes"}, "hermes"},
		{hubAgent{Name: "codex", Runtime: "  "}, "codex"},
		{hubAgent{Primary: true}, defaultAgentLabel},
	} {
		if got := c.agent.label(); got != c.want {
			t.Errorf("label(%+v) = %q, want %q", c.agent, got, c.want)
		}
	}
}
