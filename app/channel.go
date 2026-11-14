package main

// The channel: where this window's sessions and turns actually go (D0 rule 8 —
// the UI must be able to answer "which channel am I on?"). The header shows it
// as one read-only 11px tag, left of the session count; nothing about it is
// clickable, because it is a fact, not a control.
//
// The three channels roost has today:
//
//	local · hermes     the desktop's own connection to `hermes serve` on this machine
//	hub · host:port    a roostd hub over HTTP (desktop with ROOST_HUB, or the web)
//	local · herdr      the herdr adapter read directly, with no hub in between

import (
	"net/url"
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
	// "local · hermes" since M7-H1 deleted the database path.
	channelDirectHermes
	// channelDirectHerdr is the herdr TUI adapter, read directly (no hub). No
	// build selects it yet — the herdr adapter is CLI-only (M6-H1) — and the
	// value exists so the tag is right the day one does.
	channelDirectHerdr
	// channelHub is a roostd hub over HTTP.
	channelHub
)

// The tag's fixed words. They are not translated and not abbreviated: "local"
// means the window is reading this machine itself, "hub" means a daemon on some
// machine answered.
const (
	localHermesLabel = "local · hermes"
	localHerdrLabel  = "local · herdr"
	hubLabelPrefix   = "hub · "
)

// channelLabel is the header's tag for a channel: "local · hermes",
// "local · herdr", "hub · 127.0.0.1:7799", or "" when there is no source yet.
func channelLabel(kind channelKind, hubURL string) string {
	switch kind {
	case channelDirectHermes:
		return localHermesLabel
	case channelDirectHerdr:
		return localHerdrLabel
	case channelHub:
		if addr := hubAddr(hubURL); addr != "" {
			return hubLabelPrefix + addr
		}
		return strings.TrimSuffix(hubLabelPrefix, " · ")
	}
	return ""
}

// channelTag is channelLabel for a config plus its Source: a config that names
// no channel still gets the right tag from the Source it was handed (a test's
// fake source names none and shows nothing, which is honest).
func channelTag(src Source, kind channelKind, hubURL string) string {
	if kind == channelNone {
		kind = sourceChannel(src)
	}
	if kind == channelHub && hubURL == "" {
		if h, ok := src.(*httpSource); ok {
			hubURL = h.base
		}
	}
	return channelLabel(kind, hubURL)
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

// hubAddr is a hub URL's host:port: what a person needs to check when the tag
// looks wrong. A token or a path in the URL is never echoed.
func hubAddr(raw string) string {
	u, err := url.Parse(normalizeHubURL(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}
