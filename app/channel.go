package main

// The channel: where this window's sessions and turns actually go (D0 rule 8 —
// the UI must be able to answer "which channel am I on?"). The header shows it
// as one read-only 11px tag, left of the session count; nothing about it is
// clickable, because it is a fact, not a control.
//
// The tags roost has today (M3-H6 fixed the wording, and added "(offline)"):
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
	// offlineSuffix is what the tag adds when the channel cannot be used
	// (M3-H6 §4): nothing answered at that address, or it answered and refused
	// the token. It is a suffix, not a second tag: the channel is the same one,
	// it is just not working. The guidance in the main area is what says which of
	// the two it is (conn.go).
	offlineSuffix = " (offline)"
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

// offlineTag is the tag with "(offline)" on it, for a channel that cannot be
// used: an unreachable endpoint, or one that refused the token.
func offlineTag(tag string) string {
	if tag == "" {
		return ""
	}
	return tag + offlineSuffix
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
