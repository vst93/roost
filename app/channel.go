package main

// The channel: where this window's sessions and turns actually go (D0 rule 8 —
// the UI must be able to answer "which channel am I on?"). The header shows it
// as one read-only 11px tag, left of the session count; nothing about it is
// clickable, because it is a fact, not a control.
//
// The tags roost has today (M3-H6 fixed the wording; M16-H7 split the suffix):
//
//	hermes · 127.0.0.1:9119    the desktop's own connection to `hermes serve`
//	hub · 127.0.0.1:7799       a roostd hub over HTTP (desktop, or the web)
//	local · herdr              the herdr adapter read directly, no hub between
//
// The address is host:port, never the whole URL: a token or a path in it must
// not end up in a screenshot.

import (
	"strings"
)

// channelKind is where a window's data comes from.
type channelKind int

const (
	// channelNone is "no source at all": the web build's first run, before a hub
	// is set. It shows no tag rather than a guess.
	channelNone channelKind = iota
	// channelDirectHermes is the desktop's direct connection to the Hermes
	// service on this machine (REST + WS, no roost hub in between). It was
	// "local · hermes" until M7-H1 deleted the database path; M3-H6 names the
	// address, because "which Hermes?" is the question a tag answers.
	channelDirectHermes
	// channelDirectHerdr is the herdr TUI adapter, read directly (no hub). No
	// build selects it yet — the herdr adapter is CLI-only (M6-H1) — and the
	// value exists so the tag is right the day one does.
	channelDirectHerdr
	// channelHub is a roostd hub over HTTP.
	channelHub
)

// The tag's fixed words. They are not translated and not abbreviated: "hermes"
// means the window reads that service itself, "hub" means a daemon on some
// machine answered.
const (
	hermesLabelPrefix = "hermes · "
	localHerdrLabel   = "local · herdr"
	hubLabelPrefix    = "hub · "
	// The two suffixes a tag can carry (M3-H6 §4, split in M16-H7). They are
	// suffixes, not second tags: the channel is the same one, it is just not
	// working. Which suffix depends on the verdict in conn.go, because the two
	// failures have different fixes and "(offline)" for a refused token was a
	// claim roost cannot make: the service is right there, answering.
	//
	//	offlineSuffix  nothing answered at that address (start it, check the port)
	//	tokenSuffix    it answered and refused the token (paste the right one)
	//
	// (offline) has been read as "roost cannot reach anything" since M3-H6, so it
	// keeps that meaning alone; the refusal gets its own word.
	offlineSuffix = " (offline)"
	tokenSuffix   = " (token)"
	// noPushSuffix is not a failure: the channel works, it just never pushes
	// (M96-S13). The hub asked the adapter behind it and it has no event
	// subscription — codex and claude have none — so statuses on screen are what
	// the last read said, and Refresh is how they move. It is appended to a
	// working tag only: an (offline)/(token) tag already says something more
	// urgent, and the agent list that carries the push bit is asked again the
	// moment the channel answers.
	noPushSuffix = " (no push)"
	// agentSeparator joins the tag and the adapter's name when a hub serves more
	// than one (agentTag): the same separator the labels use inside a line, so
	// "hub · 127.0.0.1:7799 · herdr-core" reads as one tag with three facts.
	agentSeparator = " · "
)

// channelLabel is the header's tag for a channel: "hermes · 127.0.0.1:9119",
// "hub · 127.0.0.1:7799", "local · herdr", or "" when there is no source yet.
// The URL it is given is the endpoint's: only its host:port is shown.
func channelLabel(kind channelKind, url string) string {
	switch kind {
	case channelDirectHermes:
		if addr := endpointAddr(url); addr != "" {
			return hermesLabelPrefix + addr
		}
		return strings.TrimSuffix(hermesLabelPrefix, " · ")
	case channelDirectHerdr:
		return localHerdrLabel
	case channelHub:
		if addr := endpointAddr(url); addr != "" {
			return hubLabelPrefix + addr
		}
		return strings.TrimSuffix(hubLabelPrefix, " · ")
	}
	return ""
}

// channelTag is channelLabel for a config plus its Source: a config that names
// no channel still gets the right tag from the Source it was handed (a test's
// fake source names none and shows nothing, which is honest).
func channelTag(src Source, kind channelKind, url string) string {
	if kind == channelNone {
		kind = sourceChannel(src)
	}
	if url == "" {
		if h, ok := src.(*httpSource); ok {
			url = h.base
		}
	}
	return channelLabel(kind, url)
}

// stateTag is the header's tag for a channel's verdict (conn.go): unchanged
// while it works, "(offline)" when nothing answered, "(token)" when it answered
// and refused the token. connFailed keeps the plain tag — the list's error line
// already carries that answer's own words, and the service did reply.
func stateTag(tag string, st connState) string {
	if tag == "" {
		return ""
	}
	switch st {
	case connUnreachable:
		return tag + offlineSuffix
	case connUnauthorized:
		return tag + tokenSuffix
	}
	return tag
}

// pushTag appends the no-push suffix to a channel's verdict (M96-S13). It takes
// the tag stateTag already produced, because the two facts stack: "hub ·
// 127.0.0.1:7799 (no push)" is one channel and one limitation, not two tags.
//
// A channel that cannot be read keeps its own suffix alone: the push bit comes
// from /api/v1/agents, which an offline hub never answered.
func pushTag(tag string, st connState, pushes bool) string {
	if tag == "" || pushes || st.unavailable() {
		return tag
	}
	return tag + noPushSuffix
}

// agentTag appends which of the hub's adapters this window reads (M152-C4),
// for the case that has more than one: "hub · 127.0.0.1:7799 · herdr-core".
//
// The sidebar's agent rows already say this, but they are one press away and
// the whole column is hidden on a phone (narrow windows collapse it), so the
// header is where "which channel is this?" has to be answerable without
// touching anything — D0 rule 8, and the reason the tag exists at all. The two
// herdr runtimes are the case that made this necessary: `herdr` and
// `herdr-core` differ by a suffix in the list and not at all in a screenshot
// that does not print the name.
//
// A hub with one adapter gets the bare tag: there is nothing to choose, and a
// suffix would be a control-less distinction. So does a source that is not a
// hub (its agent list is empty by construction) and a tag that names no
// channel at all.
func agentTag(tag string, list []hubAgent, current string) string {
	if tag == "" || len(list) < 2 {
		return tag
	}
	for _, a := range list {
		if (current != "" && current == a.Name) || (current == "" && a.Primary) {
			// The name, not label(): the rows carry "herdr · tui" so the
			// runtime word is one place, next to the name it belongs to. Here
			// the job is only "which of these adapters", and a four-segment tag
			// on a phone would eat the session title.
			name := a.Name
			if name == "" {
				name = defaultAgentLabel
			}
			return tag + agentSeparator + name
		}
	}
	return tag
}

// localChannel is a Source that reads this machine directly and can say which
// local channel it is (channel.go). It lives here, not in a build-tagged file,
// because the web build has no such Source and must still compile.
type localChannel interface {
	ChannelKind() channelKind
}

// sourceChannel is the channel a Source belongs to, for the cases the config did
// not say.
func sourceChannel(src Source) channelKind {
	switch s := src.(type) {
	case nil:
		return channelNone
	case *httpSource:
		return channelHub
	case localChannel:
		return s.ChannelKind()
	}
	return channelNone
}
