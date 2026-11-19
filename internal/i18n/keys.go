package i18n

// The key set (UI contract §2.5). A key is a symbol, not an English sentence:
// the two catalogs are separate tables, so the same English word can be two
// keys with two different Chinese words ("Done" the button vs "Done" the session
// group), and rewording one screen cannot silently reword another.
//
// The names are the views' own vocabulary (refreshLabel → KeyRefresh,
// hubNeededText → KeyHubNeededText), so a call site and its key read as the same
// thing, and "which key is this string?" is answerable from either side.
//
// Nothing outside this package spells a key as a string literal: app/copy.go
// binds each key to the variable the views already use, and the tests check that
// every key declared here exists in both catalogs with the same format verbs.
type Key string

const (
	// ── the window's chrome and the composer ───────────────────────────────
	KeyRefresh         Key = "refresh"
	KeyNewSession      Key = "newSession"
	KeySend            Key = "send"
	KeyCancel          Key = "cancel"
	KeyComposerHolder  Key = "composerPlaceholder"
	KeySending         Key = "sending"
	KeyCancelled       Key = "cancelled"
	KeySendOff         Key = "sendOff"
	KeyStop            Key = "stop"
	KeyInterruptOff    Key = "interruptOff"
	KeySettings        Key = "settings"
	KeyDone            Key = "done"
	KeySave            Key = "save"
	KeyTestConnection  Key = "testConnection"
	KeyTesting         Key = "testing"
	KeyOpenSettings    Key = "openSettings"
	KeyRetry           Key = "retry"
	KeyCopy            Key = "copy"
	KeySessions        Key = "sessions"
	KeyFullOutput      Key = "fullOutput"
	KeyLoading         Key = "loading"
	KeySearching       Key = "searching"
	KeySidebarToggle   Key = "sidebarToggle"
	KeyCancelTurnLabel Key = "cancelTurn"

	// ── the sidebar ────────────────────────────────────────────────────────
	KeyAgent        Key = "agent"
	KeyAgentDefault Key = "agentDefault"
	KeyAgentDead    Key = "agentDead"
	KeyGroupBlocked Key = "groupBlocked"
	KeyGroupWorking Key = "groupWorking"
	KeyGroupDone    Key = "groupDone"
	KeyGroupIdle    Key = "groupIdle"

	// ── the transcript ─────────────────────────────────────────────────────
	KeyPickText        Key = "pickText"
	KeyPickHint        Key = "pickHint"
	KeyPickHintNarrow  Key = "pickHintNarrow"
	KeyNewTitle        Key = "newTitle"
	KeyExternalChip    Key = "externalChip"
	KeyExternalConfirm Key = "externalConfirm"
	KeyUntitled        Key = "untitled"
	KeyAuthorYou       Key = "authorYou"
	KeyAuthorAssistant Key = "authorAssistant"
	KeyAuthorThinking  Key = "authorThinking"
	KeyCodeHeading     Key = "codeHeading"
	KeyJustNow         Key = "justNow"
	KeyMinutesAgo      Key = "minutesAgo"
	KeyHoursAgo        Key = "hoursAgo"
	KeyDaysAgo         Key = "daysAgo"
	KeyNoTime          Key = "noTime"
	KeyMsgOne          Key = "msgOne"
	KeyMsgMany         Key = "msgMany"
	KeySessionOne      Key = "sessionOne"
	KeySessionMany     Key = "sessionMany"
	KeyToolCall        Key = "toolCall"
	KeyToolResult      Key = "toolResult"
	KeyToolGeneric     Key = "toolGeneric"

	// ── the status words (D2's five states) ────────────────────────────────
	KeyStatusBlocked Key = "statusBlocked"
	KeyStatusWorking Key = "statusWorking"
	KeyStatusDone    Key = "statusDone"
	KeyStatusIdle    Key = "statusIdle"
	KeyStatusUnknown Key = "statusUnknown"

	// ── search ─────────────────────────────────────────────────────────────
	KeySearchPlaceholder Key = "searchPlaceholder"
	KeySearchClear       Key = "searchClear"
	KeySearchOff         Key = "searchOff"
	KeySearchNoHits      Key = "searchNoHits"

	// ── the approvals panel ────────────────────────────────────────────────
	KeyApprovalsTitle       Key = "approvalsTitle"
	KeyApprovalCannotAnswer Key = "approvalCannotAnswer"
	KeyApprovalValueHolder  Key = "approvalValuePlaceholder"
	KeyApprovalReply        Key = "approvalReply"
	KeyApprovalAnswerFailed Key = "approvalAnswerFailed"
	KeyApprovalRefresh      Key = "approvalRefresh"
	KeyClarifyPlaceholder   Key = "clarifyPlaceholder"
	KeyApprovalSend         Key = "approvalSend"
	KeyApprovalsMore        Key = "approvalsMore"

	// ── the connect guidance ───────────────────────────────────────────────
	KeyConnectHermesTitle        Key = "connectHermesTitle"
	KeyConnectHermesLine         Key = "connectHermesLine"
	KeyConnectHermesUnauthorized Key = "connectHermesUnauthorized"
	KeyConnectHubTitle           Key = "connectHubTitle"
	KeyConnectHubLine            Key = "connectHubLine"
	KeyConnectHubUnauthorized    Key = "connectHubUnauthorized"
	KeyRepairTitle               Key = "repairTitle"
	KeyHubNeededText             Key = "hubNeededText"
	KeyHubNeededHint             Key = "hubNeededHint"
	KeyUseHubToken               Key = "useHubToken"
	KeyHubTokenCaption           Key = "hubTokenCaption"
	KeyHubTokenSameNote          Key = "hubTokenSameNote"
	KeyRepairAgentDown           Key = "repairAgentDown"
	KeyChannelOffline            Key = "channelOffline"
	KeyChannelToken              Key = "channelToken"
	KeyChannelNoPush             Key = "channelNoPush"

	// ── the settings panel ─────────────────────────────────────────────────
	KeyGroupConnection Key = "groupConnection"
	KeyGroupAppearance Key = "groupAppearance"
	KeyGroupLanguage   Key = "groupLanguage"
	KeyGroupAbout      Key = "groupAbout"

	KeyHermesHeading      Key = "hermesHeading"
	KeyHermesSectionName  Key = "hermesSectionName"
	KeyHermesURLLabel     Key = "hermesURLLabel"
	KeyHermesTokenLabel   Key = "hermesTokenLabel"
	KeyHermesAuthLabel    Key = "hermesAuthLabel"
	KeyHermesUserLabel    Key = "hermesUserLabel"
	KeyHermesPassLabel    Key = "hermesPassLabel"
	KeyAuthTokenSegment   Key = "authTokenSegment"
	KeyAuthPasswordSegmnt Key = "authPasswordSegment"
	KeyHermesAuthNote     Key = "hermesAuthNote"
	KeyHermesAuthIncompl  Key = "hermesAuthIncomplete"

	KeyHubHeading     Key = "hubHeading"
	KeyHubSectionName Key = "hubSectionName"
	KeyHubURLLabel    Key = "hubURLLabel"
	KeyHubTokenLabel  Key = "hubTokenLabel"

	KeyAppearanceSectionName Key = "appearanceSectionName"
	KeyThemeBlackSegment     Key = "themeBlackSegment"
	KeyThemeWhiteSegment     Key = "themeWhiteSegment"
	KeyThemeGraySegment      Key = "themeGraySegment"
	KeyAppearanceNote        Key = "appearanceNote"
	KeyAppearanceNoteWeb     Key = "appearanceNoteWeb"

	KeyLanguageSectionName Key = "languageSectionName"
	KeyLanguageLabel       Key = "languageLabel"
	KeyLanguageNote        Key = "languageNote"
	KeyLanguageNoteWeb     Key = "languageNoteWeb"

	KeyAboutSectionName Key = "aboutSectionName"
	KeyAboutIntro       Key = "aboutIntro"
	KeyAboutStoreLabel  Key = "aboutStoreLabel"
	KeyAboutChannelLbl  Key = "aboutChannelLabel"
	KeyAboutWebStore    Key = "aboutWebStore"
	KeyAboutNoChannel   Key = "aboutNoChannel"
	KeySavedHermes      Key = "savedHermes"
	KeySavedHub         Key = "savedHub"

	// ── the settings panel's per-field lines (§2.6) ────────────────────────
	KeyHelpHermesURL     Key = "helpHermesURL"
	KeyHelpHermesToken   Key = "helpHermesToken"
	KeyHelpHermesAccount Key = "helpHermesAccount"
	KeyHelpHubURL        Key = "helpHubURL"
	KeyHelpHubToken      Key = "helpHubToken"

	// ── Test connection's answers ──────────────────────────────────────────
	KeyProbeOK            Key = "probeOK"
	KeyProbeLoggedIn      Key = "probeLoggedIn"
	KeyProbeCredAccount   Key = "probeCredAccount"
	KeyProbeCredNone      Key = "probeCredNone"
	KeyProbeCredLocal     Key = "probeCredLocal"
	KeyProbeCredBearer    Key = "probeCredBearer"
	KeyProbeHermesNoSvc   Key = "probeHermesNoService"
	KeyProbeHermesRefused Key = "probeHermesRefused"
	KeyProbeHubRefused    Key = "probeHubRefused"
	KeyProbeHubThisToken  Key = "probeHubThisToken"
	KeyProbeHubPasteToken Key = "probeHubPasteToken"
	KeyProbeHubAgentDown  Key = "probeHubAgentDown"
	KeyProbeHubNoAgent    Key = "probeHubNoAgent"
	KeyProbeHubAnswered   Key = "probeHubAnswered"
	KeyProbeHubTimeout    Key = "probeHubTimeout"
	KeyProbeHubNoService  Key = "probeHubNoService"

	// ── the settings document's own failures ───────────────────────────────
	KeyHubIncomplete     Key = "hubIncomplete"
	KeyBrowserNoStore    Key = "browserNoStore"
	KeyNoConfigDirectory Key = "noConfigDirectory"
)

// AllKeys is every key, in declaration order per area, for the tests that walk
// the two catalogs against each other.
func AllKeys() []Key {
	return []Key{
		KeyRefresh, KeyNewSession, KeySend, KeyCancel, KeyComposerHolder,
		KeySending, KeyCancelled, KeySendOff, KeyStop, KeyInterruptOff,
		KeySettings, KeyDone, KeySave, KeyTestConnection, KeyTesting,
		KeyOpenSettings, KeyRetry, KeyCopy, KeySessions, KeyFullOutput,
		KeyLoading, KeySearching, KeySidebarToggle, KeyCancelTurnLabel,

		KeyAgent, KeyAgentDefault, KeyAgentDead, KeyGroupBlocked,
		KeyGroupWorking, KeyGroupDone, KeyGroupIdle,

		KeyPickText, KeyPickHint, KeyPickHintNarrow, KeyNewTitle,
		KeyExternalChip, KeyExternalConfirm, KeyUntitled, KeyAuthorYou,
		KeyAuthorAssistant, KeyAuthorThinking, KeyCodeHeading, KeyJustNow,
		KeyMinutesAgo, KeyHoursAgo, KeyDaysAgo, KeyNoTime, KeyMsgOne,
		KeyMsgMany, KeySessionOne, KeySessionMany, KeyToolCall, KeyToolResult,
		KeyToolGeneric,

		KeyStatusBlocked, KeyStatusWorking, KeyStatusDone, KeyStatusIdle,
		KeyStatusUnknown,

		KeySearchPlaceholder, KeySearchClear, KeySearchOff, KeySearchNoHits,

		KeyApprovalsTitle, KeyApprovalCannotAnswer, KeyApprovalValueHolder,
		KeyApprovalReply, KeyApprovalAnswerFailed, KeyApprovalRefresh,
		KeyClarifyPlaceholder, KeyApprovalSend, KeyApprovalsMore,

		KeyConnectHermesTitle, KeyConnectHermesLine,
		KeyConnectHermesUnauthorized, KeyConnectHubTitle, KeyConnectHubLine,
		KeyConnectHubUnauthorized, KeyRepairTitle, KeyHubNeededText,
		KeyHubNeededHint, KeyUseHubToken, KeyHubTokenCaption,
		KeyHubTokenSameNote, KeyRepairAgentDown, KeyChannelOffline,
		KeyChannelToken, KeyChannelNoPush,

		KeyGroupConnection, KeyGroupAppearance, KeyGroupLanguage, KeyGroupAbout,

		KeyHermesHeading, KeyHermesSectionName, KeyHermesURLLabel,
		KeyHermesTokenLabel, KeyHermesAuthLabel, KeyHermesUserLabel,
		KeyHermesPassLabel, KeyAuthTokenSegment, KeyAuthPasswordSegmnt,
		KeyHermesAuthNote, KeyHermesAuthIncompl,

		KeyHubHeading, KeyHubSectionName, KeyHubURLLabel, KeyHubTokenLabel,

		KeyAppearanceSectionName, KeyThemeBlackSegment, KeyThemeWhiteSegment,
		KeyThemeGraySegment, KeyAppearanceNote, KeyAppearanceNoteWeb,

		KeyLanguageSectionName, KeyLanguageLabel, KeyLanguageNote,
		KeyLanguageNoteWeb,

		KeyAboutSectionName, KeyAboutIntro, KeyAboutStoreLabel,
		KeyAboutChannelLbl, KeyAboutWebStore, KeyAboutNoChannel, KeySavedHermes,
		KeySavedHub,

		KeyHelpHermesURL, KeyHelpHermesToken, KeyHelpHermesAccount,
		KeyHelpHubURL, KeyHelpHubToken,

		KeyProbeOK, KeyProbeLoggedIn, KeyProbeCredAccount, KeyProbeCredNone,
		KeyProbeCredLocal, KeyProbeCredBearer, KeyProbeHermesNoSvc,
		KeyProbeHermesRefused, KeyProbeHubRefused, KeyProbeHubThisToken,
		KeyProbeHubPasteToken, KeyProbeHubAgentDown, KeyProbeHubNoAgent,
		KeyProbeHubAnswered, KeyProbeHubTimeout, KeyProbeHubNoService,

		KeyHubIncomplete, KeyBrowserNoStore, KeyNoConfigDirectory,
	}
}
