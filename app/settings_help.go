package main

// The settings panel's explanations (M157-U4, contract §2.6).
//
// Every field gets one line under it saying what it is for and what happens when
// it is wrong. The line is a *sibling* Text under the field, never a tooltip, a
// popover or anything absolutely positioned: the contract forbids floating hints
// (and a tooltip is unreadable on a touch screen anyway), so a person reading
// the form reads the explanation as part of the form.
//
// The words live here rather than beside the layout so that U5's i18n pass has
// one file to turn into a table, and so that "does every field have a line?"
// is a question a test can answer by reading this file's constants.

// The group eyebrows: connection / appearance / about (contract §2.6's
// grouping). Language is U5's section and joins this list then.
const (
	groupConnection = "Connection"
	groupAppearance = "Appearance"
	groupAbout      = "About"
)

// The Hermes section's lines. The authentication picker's is the long one
// (hermesAuthNote in main.go): which mechanism to pick and where each value
// comes from is the part a person cannot guess from two fields.
const (
	helpHermesURL = "The address `hermes serve` is listening on. Leave the port alone " +
		"unless you started it with --port."
	helpHermesToken = "The deployment secret the service was started with " +
		"(HERMES_DASHBOARD_SESSION_TOKEN=…). Pasted, it connects at once."
	helpHermesAccount = "The dashboard.basic_auth credentials. roost logs in for you and " +
		"keeps the session token it receives."
)

// The Hub section's lines.
const (
	helpHubURL = "The address `roostd serve` is listening on, on whichever machine runs " +
		"it. A LAN address works too."
	helpHubToken = "The hub's bearer token: the file `token` beside roost's settings on " +
		"the machine running the hub. `roostd token rotate` rewrites it."
)

// The About section: what roost is, where its settings are, and which channel
// this window is actually on. All three are facts the window holds, not prose
// about itself.
const (
	helpAboutIntro = "roost reads agents through their own interfaces. It never writes " +
		"their config, their database or their terminal."
	aboutStoreLabel   = "Settings file"
	aboutChannelLabel = "In use"
	aboutWebStore     = "this browser's storage (a page has no file)"
	// noChannelText is the About group's answer before a hub is set (the web
	// build's first run): nothing is being read, and saying so is more useful
	// than an empty cell.
	noChannelText    = "nothing yet"
	aboutSectionName = "About roost"
)

// The two Save confirmations. A Save that worked used to close the sheet and say
// nothing, which is the same screen as a Save that did nothing; the sentence
// says which endpoint the window is on now (contract §2.6).
const (
	savedHermesText = "Saved. This window reads this Hermes service now."
	savedHubText    = "Saved. This window reads this hub now."
)
