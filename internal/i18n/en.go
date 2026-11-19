package i18n

// The English catalog (UI contract §2.5). One line per key in keys.go, and the
// wording is the window's own — these are the sentences that were hardcoded in
// app/*.go before U5 moved them here, unchanged.
//
// TestCatalogsAgree fails if this table and keys.go disagree in either
// direction: a key with no line is a blank label at run time, and a line with no
// key is a translation nobody can reach.
var catalogEN = map[Key]string{
	// ── the window's chrome and the composer ───────────────────────────────
	KeyRefresh:         "Refresh",
	KeyNewSession:      "New session",
	KeySend:            "Send",
	KeyCancel:          "Cancel",
	KeyComposerHolder:  "Message the agent…",
	KeySending:         "Sending…",
	KeyCancelled:       "Cancelled.",
	KeySendOff:         "This channel cannot send a turn.",
	KeyStop:            "Stop",
	KeyInterruptOff:    "This channel cannot stop a turn.",
	KeySettings:        "Settings",
	KeyDone:            "Done",
	KeySave:            "Save",
	KeyTestConnection:  "Test connection",
	KeyTesting:         "Testing…",
	KeyOpenSettings:    "Open settings",
	KeyRetry:           "Retry",
	KeyCopy:            "Copy",
	KeySessions:        "Sessions",
	KeyFullOutput:      "Full output",
	KeyLoading:         "Loading…",
	KeySearching:       "Searching…",
	KeySidebarToggle:   "Sessions",
	KeyCancelTurnLabel: "Cancel",

	// ── the sidebar ────────────────────────────────────────────────────────
	KeyAgent:        "Agent",
	KeyAgentDefault: "default",
	KeyAgentDead:    " (unavailable)",
	KeyGroupBlocked: "Needs you",
	KeyGroupWorking: "Working",
	KeyGroupDone:    "Done",
	KeyGroupIdle:    "Idle",

	// ── the transcript ─────────────────────────────────────────────────────
	KeyPickText:        "Pick a session",
	KeyPickHint:        "Choose one on the left.",
	KeyPickHintNarrow:  "Tap Sessions to pick one.",
	KeyNewTitle:        "New session in ~",
	KeyExternalChip:    "external",
	KeyExternalConfirm: "External session — press Send again to confirm.",
	KeyUntitled:        "(untitled)",
	KeyAuthorYou:       "You",
	KeyAuthorAssistant: "Assistant",
	KeyAuthorThinking:  "thinking",
	KeyCodeHeading:     "output · %s chars",
	KeyJustNow:         "just now",
	KeyMinutesAgo:      "%dm ago",
	KeyHoursAgo:        "%dh ago",
	KeyDaysAgo:         "%dd ago",
	KeyNoTime:          "—",
	KeyMsgOne:          "1 msg",
	KeyMsgMany:         "%d msgs",
	KeySessionOne:      "1 session",
	KeySessionMany:     "%d sessions",
	KeyToolCall:        "tool_call",
	KeyToolResult:      "tool_result",
	KeyToolGeneric:     "tool",

	// ── the status words (D2's five states) ────────────────────────────────
	KeyStatusBlocked: "blocked",
	KeyStatusWorking: "working",
	KeyStatusDone:    "done",
	KeyStatusIdle:    "idle",
	KeyStatusUnknown: "unknown",

	// ── search ─────────────────────────────────────────────────────────────
	KeySearchPlaceholder: "Search the agent's index…",
	KeySearchClear:       "Clear search",
	KeySearchOff:         "This channel has no search index.",
	KeySearchNoHits:      "No matches.",

	// ── the approvals panel ────────────────────────────────────────────────
	KeyApprovalsTitle:       "Waiting for you",
	KeyApprovalCannotAnswer: "roost cannot answer this one — open the agent's own window.",
	KeyApprovalValueHolder:  "value",
	KeyApprovalReply:        "Reply",
	KeyApprovalAnswerFailed: "the answer did not go through",
	KeyApprovalRefresh:      "Re-read",
	KeyClarifyPlaceholder:   "your answer",
	KeyApprovalSend:         "Answer",
	KeyApprovalsMore:        "%d more waiting",

	// ── the connect guidance ───────────────────────────────────────────────
	KeyConnectHermesTitle:        "Connect to Hermes",
	KeyConnectHermesLine:         "roost reads Hermes through its server, never its database.",
	KeyConnectHermesUnauthorized: "The service is up but rejected the token.",
	KeyConnectHubTitle:           "Connect to a hub",
	KeyConnectHubLine:            "roost reads sessions through a hub, never the agent's database.",
	KeyConnectHubUnauthorized: "The hub is up but rejected the token. If it was just rotated, " +
		"paste the new one — that is ~/.config/roost/token on the machine running the hub.",
	KeyRepairTitle:     "The agent's service is not running",
	KeyHubNeededText:   "Set a hub to continue",
	KeyHubNeededHint:   "Point roost at your hub, then Save.",
	KeyUseHubToken:     "Use the hub's token",
	KeyHubTokenCaption: "read from %s",
	KeyHubTokenSameNote: "That file holds the token the hub just refused, so the hub is running " +
		"with a different one — $ROOST_TOKEN, --token or --token-file.",
	KeyRepairAgentDown: "the agent's service behind the hub is not running",
	KeyChannelOffline:  " (offline)",
	KeyChannelToken:    " (token)",
	KeyChannelNoPush:   " (no push)",

	// ── the settings panel ─────────────────────────────────────────────────
	KeyGroupConnection: "Connection",
	KeyGroupAppearance: "Appearance",
	KeyGroupLanguage:   "Language",
	KeyGroupAbout:      "About",

	KeyHermesHeading:      "Hermes",
	KeyHermesSectionName:  "Hermes settings",
	KeyHermesURLLabel:     "Hermes URL",
	KeyHermesTokenLabel:   "Session token",
	KeyHermesAuthLabel:    "Authentication",
	KeyHermesUserLabel:    "Username",
	KeyHermesPassLabel:    "Password",
	KeyAuthTokenSegment:   "Token",
	KeyAuthPasswordSegmnt: "Account + password",
	KeyHermesAuthNote: "Token: the value the instance was started with " +
		"(HERMES_DASHBOARD_SESSION_TOKEN=…); works locally and on a remote dashboard. " +
		"Account + password: the dashboard.basic_auth credentials; roost logs in for you and keeps " +
		"the session token it receives.",
	KeyHermesAuthIncompl: "Account + password needs both a username and a password.",

	KeyHubHeading:     "Hub",
	KeyHubSectionName: "Hub settings",
	KeyHubURLLabel:    "Hub URL",
	KeyHubTokenLabel:  "Token",

	KeyAppearanceSectionName: "Appearance settings",
	KeyThemeBlackSegment:     "Black",
	KeyThemeWhiteSegment:     "White",
	KeyThemeGraySegment:      "Gray",
	KeyAppearanceNote: "Black, white or gray: the whole window changes now, " +
		"and the choice is saved in roost's settings file.",
	KeyAppearanceNoteWeb: "Black, white or gray: the whole window changes now, " +
		"and the choice is saved in this browser.",

	KeyLanguageSectionName: "Language settings",
	KeyLanguageLabel:       "Language",
	KeyLanguageNote: "Every word in this window changes now, " +
		"and the choice is saved in roost's settings file.",
	KeyLanguageNoteWeb: "Every word in this window changes now, " +
		"and the choice is saved in this browser.",

	KeyAboutSectionName: "About roost",
	KeyAboutIntro: "roost reads agents through their own interfaces. It never writes " +
		"their config, their database or their terminal.",
	KeyAboutStoreLabel: "Settings file",
	KeyAboutChannelLbl: "In use",
	KeyAboutWebStore:   "this browser's storage (a page has no file)",
	KeyAboutNoChannel:  "nothing yet",
	KeySavedHermes:     "Saved. This window reads this Hermes service now.",
	KeySavedHub:        "Saved. This window reads this hub now.",

	// ── the settings panel's per-field lines (§2.6) ────────────────────────
	KeyHelpHermesURL: "The address `hermes serve` is listening on. Leave the port alone " +
		"unless you started it with --port.",
	KeyHelpHermesToken: "The deployment secret the service was started with " +
		"(HERMES_DASHBOARD_SESSION_TOKEN=…). Pasted, it connects at once.",
	KeyHelpHermesAccount: "The dashboard.basic_auth credentials. roost logs in for you and " +
		"keeps the session token it receives.",
	KeyHelpHubURL: "The address `roostd serve` is listening on, on whichever machine runs " +
		"it. A LAN address works too.",
	KeyHelpHubToken: "The hub's bearer token: the file `token` beside roost's settings on " +
		"the machine running the hub. `roostd token rotate` rewrites it.",

	// ── Test connection's answers ──────────────────────────────────────────
	KeyProbeOK:            "ok · %s · %d sessions",
	KeyProbeLoggedIn:      " (logged in with the account, %d login(s))",
	KeyProbeCredAccount:   "account + password (Bearer)",
	KeyProbeCredNone:      "no credential",
	KeyProbeCredLocal:     "session token (local header)",
	KeyProbeCredBearer:    "session token (Bearer)",
	KeyProbeHermesNoSvc:   "no service is listening at %s",
	KeyProbeHermesRefused: "the service at %s rejected the token",
	KeyProbeHubRefused:    "the hub at %s rejected the token",
	KeyProbeHubThisToken:  " — this is the token it wrote",
	KeyProbeHubPasteToken: " — paste the one it wrote (roostd token rotate rewrites it)",
	KeyProbeHubAgentDown:  "the hub at %s is up, but the agent behind it is not",
	KeyProbeHubNoAgent:    "the hub at %s cannot reach its agent: %s",
	KeyProbeHubAnswered:   "the hub at %s answered %s",
	KeyProbeHubTimeout:    "the hub at %s did not answer in time",
	KeyProbeHubNoService:  "no hub is listening at %s",

	// ── the settings document's own failures ───────────────────────────────
	KeyHubIncomplete:     "hub: both the URL and the token are required",
	KeyBrowserNoStore:    "this browser does not allow localStorage",
	KeyNoConfigDirectory: "settings: no config directory to write to",
}
