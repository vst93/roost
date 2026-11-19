package main

// The copy table, bound to the names the views already use (UI contract §2.5).
//
// Every user-facing word in this package is a variable declared here, filled
// from internal/i18n's catalogs. The views still say ui.Val(sendLabel) and
// still compare strings — what changed is that these are no longer compile-time
// constants: loadCopy re-reads them whenever the window builds its tree, so a
// language switch is the same kind of event a theme switch is (main.go's root
// rebuilds, the words come back in the new language).
//
// # Why variables rather than functions
//
// A `func() string` at every call site would mean ui.Val(sendLabel()) in a
// hundred places, and ui.Val needs a value, not a closure, where the text is a
// one-shot prop. Variables plus one loader keep the call sites exactly as they
// were — which is the property that let U5 move a hundred strings without
// touching the layout, the tests, or the automation that finds controls by their
// word.
//
// # Initialization
//
// Each variable starts at its English line, so a test that reads one without
// mounting a window (or a probe that reads one before the first build) gets a
// real sentence rather than "". loadCopy then replaces all of them with the
// current locale's, which on a first run is the environment's ($LANG) and after
// that is whatever the settings panel saved.
//
// # What is *not* here
//
// Log lines (`log.Printf("roost: …")`), wire words (JSON keys, HTTP headers), the
// hub's own error envelopes and the commands a person copies (`hermes serve`,
// `roostd token rotate`) stay as they are: they are not prose for a reader of
// this window, and translating a command would break it. app/i18n_test.go's scan
// whitelists exactly those shapes, so the rule it enforces is "every literal that
// reaches a Text, a Label or a placeholder is a key", not "no literal anywhere".

import "github.com/vst93/roost/internal/i18n"

// en is the fallback the declarations below start from: English, always present.
func en(key i18n.Key) string { return i18n.T(i18n.EN, key) }

// The chrome, the composer and the sidebar.
var (
	refreshLabel       = en(i18n.KeyRefresh)
	newLabel           = en(i18n.KeyNewSession)
	sendLabel          = en(i18n.KeySend)
	cancelLabel        = en(i18n.KeyCancel)
	placeholder        = en(i18n.KeyComposerHolder)
	sendingLabel       = en(i18n.KeySending)
	cancelledText      = en(i18n.KeyCancelled)
	sendOffText        = en(i18n.KeySendOff)
	stopLabel          = en(i18n.KeyStop)
	interruptOffText   = en(i18n.KeyInterruptOff)
	settingsLabel      = en(i18n.KeySettings)
	doneLabel          = en(i18n.KeyDone)
	saveLabel          = en(i18n.KeySave)
	testLabel          = en(i18n.KeyTestConnection)
	testingLabel       = en(i18n.KeyTesting)
	openSettingsLabel  = en(i18n.KeyOpenSettings)
	retryLabel         = en(i18n.KeyRetry)
	copyLabel          = en(i18n.KeyCopy)
	sidebarLabel       = en(i18n.KeySessions)
	fullOutputLabel    = en(i18n.KeyFullOutput)
	loadingText        = en(i18n.KeyLoading)
	searchingText      = en(i18n.KeySearching)
	agentsLabel        = en(i18n.KeyAgent)
	defaultAgentLabel  = en(i18n.KeyAgentDefault)
	deadAgentSuffix    = en(i18n.KeyAgentDead)
	externalConfirmTxt = en(i18n.KeyExternalConfirm)
	newTitle           = en(i18n.KeyNewTitle)
	pickText           = en(i18n.KeyPickText)
	pickHint           = en(i18n.KeyPickHint)
	pickHintNarrow     = en(i18n.KeyPickHintNarrow)
)

// The three session groups, in the order the sidebar shows them (views.go's
// sessionGroups). They are words rather than keys here because the grouping code
// compares a status's group by its title.
var (
	groupBlockedTitle = en(i18n.KeyGroupBlocked)
	groupWorkingTitle = en(i18n.KeyGroupWorking)
	groupDoneTitle    = en(i18n.KeyGroupDone)
	groupIdleTitle    = en(i18n.KeyGroupIdle)
)

// The approvals panel.
var (
	approvalsTitle           = en(i18n.KeyApprovalsTitle)
	approvalCannotAnswer     = en(i18n.KeyApprovalCannotAnswer)
	approvalValuePlaceholder = en(i18n.KeyApprovalValueHolder)
	approvalReplyLabel       = en(i18n.KeyApprovalReply)
	approvalAnswerFailed     = en(i18n.KeyApprovalAnswerFailed)
	approvalRefreshLabel     = en(i18n.KeyApprovalRefresh)
	clarifyPlaceholder       = en(i18n.KeyClarifyPlaceholder)
	approvalSendLabel        = en(i18n.KeyApprovalSend)
)

// Search.
var (
	searchPlaceholder = en(i18n.KeySearchPlaceholder)
	searchClearLabel  = en(i18n.KeySearchClear)
	searchOffText     = en(i18n.KeySearchOff)
	searchNoHitsText  = en(i18n.KeySearchNoHits)
)

// The connect guidance.
var (
	connectHermesTitle        = en(i18n.KeyConnectHermesTitle)
	connectHermesLine         = en(i18n.KeyConnectHermesLine)
	connectHermesUnauthorized = en(i18n.KeyConnectHermesUnauthorized)
	connectHubTitle           = en(i18n.KeyConnectHubTitle)
	connectHubLine            = en(i18n.KeyConnectHubLine)
	connectHubUnauthorized    = en(i18n.KeyConnectHubUnauthorized)
	repairTitle               = en(i18n.KeyRepairTitle)
	hubNeededText             = en(i18n.KeyHubNeededText)
	hubNeededHint             = en(i18n.KeyHubNeededHint)
	useHubTokenLabel          = en(i18n.KeyUseHubToken)
	hubTokenSameNote          = en(i18n.KeyHubTokenSameNote)
)

// The settings panel's groups, sections and fields.
var (
	groupConnection       = en(i18n.KeyGroupConnection)
	groupAppearance       = en(i18n.KeyGroupAppearance)
	groupLanguage         = en(i18n.KeyGroupLanguage)
	groupAbout            = en(i18n.KeyGroupAbout)
	hermesLabel           = en(i18n.KeyHermesHeading)
	hubLabel              = en(i18n.KeyHubHeading)
	hermesSectionName     = en(i18n.KeyHermesSectionName)
	hubSectionName        = en(i18n.KeyHubSectionName)
	hermesURLLabel        = en(i18n.KeyHermesURLLabel)
	hermesTokenLabel      = en(i18n.KeyHermesTokenLabel)
	hermesAuthLabel       = en(i18n.KeyHermesAuthLabel)
	hermesUserLabel       = en(i18n.KeyHermesUserLabel)
	hermesPassLabel       = en(i18n.KeyHermesPassLabel)
	hubURLLabel           = en(i18n.KeyHubURLLabel)
	hubTokenLabel         = en(i18n.KeyHubTokenLabel)
	appearanceLabel       = en(i18n.KeyGroupAppearance)
	appearanceSectionName = en(i18n.KeyAppearanceSectionName)
	languageSectionName   = en(i18n.KeyLanguageSectionName)
	aboutSectionName      = en(i18n.KeyAboutSectionName)
	aboutStoreLabel       = en(i18n.KeyAboutStoreLabel)
	aboutChannelLabel     = en(i18n.KeyAboutChannelLbl)
	aboutWebStore         = en(i18n.KeyAboutWebStore)
	noChannelText         = en(i18n.KeyAboutNoChannel)
	savedHermesText       = en(i18n.KeySavedHermes)
	savedHubText          = en(i18n.KeySavedHub)
)

// The per-field explanation lines (§2.6).
var (
	helpHermesURL     = en(i18n.KeyHelpHermesURL)
	helpHermesToken   = en(i18n.KeyHelpHermesToken)
	helpHermesAccount = en(i18n.KeyHelpHermesAccount)
	helpHubURL        = en(i18n.KeyHelpHubURL)
	helpHubToken      = en(i18n.KeyHelpHubToken)
	helpAboutIntro    = en(i18n.KeyAboutIntro)
)

// The sentences that are built from more than one catalog line. They are
// functions rather than variables because their parts move independently: the
// caption under "Use the hub's token" carries a path, and the credential line
// under a Test connection's answer carries a login count.
// The language picker's two words. They are not in the catalogs: each language
// names itself, so a person looking for their own finds it by reading it rather
// than by translating "Chinese" from a language they may not read.
const (
	langEnglishSegment = "English"
	langChineseSegment = "简体中文"
)

var (
	// authModeWords is the authentication picker's two segments, in the panel's
	// order (token first: it needs no password).
	authModeTokenSegment    = en(i18n.KeyAuthTokenSegment)
	authModePasswordSegment = en(i18n.KeyAuthPasswordSegmnt)
	hermesAuthNote          = en(i18n.KeyHermesAuthNote)
	hermesAuthIncomplete    = en(i18n.KeyHermesAuthIncompl)

	// The appearance picker's three segments, in themeOrder's order.
	themeBlackSegment = en(i18n.KeyThemeBlackSegment)
	themeWhiteSegment = en(i18n.KeyThemeWhiteSegment)
	themeGraySegment  = en(i18n.KeyThemeGraySegment)


	// appearanceNote and appearanceNoteWeb are two sentences for two builds: the
	// desktop writes roost's settings file, the browser has only its own storage.
	appearanceNote    = en(i18n.KeyAppearanceNote)
	appearanceNoteWeb = en(i18n.KeyAppearanceNoteWeb)
	languageNote      = en(i18n.KeyLanguageNote)
	languageNoteWeb   = en(i18n.KeyLanguageNoteWeb)
)

// loadCopy reads every word above in a locale. It runs before each build of the
// tree (main.go's root), so a language switch and a theme switch are the same
// kind of change: one re-render, no restart.
func loadCopy(l i18n.Locale) {
	i18n.SetCurrent(l)
	refreshLabel = i18n.S(i18n.KeyRefresh)
	newLabel = i18n.S(i18n.KeyNewSession)
	sendLabel = i18n.S(i18n.KeySend)
	cancelLabel = i18n.S(i18n.KeyCancel)
	placeholder = i18n.S(i18n.KeyComposerHolder)
	sendingLabel = i18n.S(i18n.KeySending)
	cancelledText = i18n.S(i18n.KeyCancelled)
	sendOffText = i18n.S(i18n.KeySendOff)
	stopLabel = i18n.S(i18n.KeyStop)
	interruptOffText = i18n.S(i18n.KeyInterruptOff)
	settingsLabel = i18n.S(i18n.KeySettings)
	doneLabel = i18n.S(i18n.KeyDone)
	saveLabel = i18n.S(i18n.KeySave)
	testLabel = i18n.S(i18n.KeyTestConnection)
	testingLabel = i18n.S(i18n.KeyTesting)
	openSettingsLabel = i18n.S(i18n.KeyOpenSettings)
	retryLabel = i18n.S(i18n.KeyRetry)
	copyLabel = i18n.S(i18n.KeyCopy)
	sidebarLabel = i18n.S(i18n.KeySessions)
	fullOutputLabel = i18n.S(i18n.KeyFullOutput)
	loadingText = i18n.S(i18n.KeyLoading)
	searchingText = i18n.S(i18n.KeySearching)
	agentsLabel = i18n.S(i18n.KeyAgent)
	defaultAgentLabel = i18n.S(i18n.KeyAgentDefault)
	deadAgentSuffix = i18n.S(i18n.KeyAgentDead)
	externalConfirmTxt = i18n.S(i18n.KeyExternalConfirm)
	newTitle = i18n.S(i18n.KeyNewTitle)
	pickText = i18n.S(i18n.KeyPickText)
	pickHint = i18n.S(i18n.KeyPickHint)
	pickHintNarrow = i18n.S(i18n.KeyPickHintNarrow)

	groupBlockedTitle = i18n.S(i18n.KeyGroupBlocked)
	groupWorkingTitle = i18n.S(i18n.KeyGroupWorking)
	groupDoneTitle = i18n.S(i18n.KeyGroupDone)
	groupIdleTitle = i18n.S(i18n.KeyGroupIdle)

	approvalsTitle = i18n.S(i18n.KeyApprovalsTitle)
	approvalCannotAnswer = i18n.S(i18n.KeyApprovalCannotAnswer)
	approvalValuePlaceholder = i18n.S(i18n.KeyApprovalValueHolder)
	approvalReplyLabel = i18n.S(i18n.KeyApprovalReply)
	approvalAnswerFailed = i18n.S(i18n.KeyApprovalAnswerFailed)
	approvalRefreshLabel = i18n.S(i18n.KeyApprovalRefresh)
	clarifyPlaceholder = i18n.S(i18n.KeyClarifyPlaceholder)
	approvalSendLabel = i18n.S(i18n.KeyApprovalSend)

	searchPlaceholder = i18n.S(i18n.KeySearchPlaceholder)
	searchClearLabel = i18n.S(i18n.KeySearchClear)
	searchOffText = i18n.S(i18n.KeySearchOff)
	searchNoHitsText = i18n.S(i18n.KeySearchNoHits)

	connectHermesTitle = i18n.S(i18n.KeyConnectHermesTitle)
	connectHermesLine = i18n.S(i18n.KeyConnectHermesLine)
	connectHermesUnauthorized = i18n.S(i18n.KeyConnectHermesUnauthorized)
	connectHubTitle = i18n.S(i18n.KeyConnectHubTitle)
	connectHubLine = i18n.S(i18n.KeyConnectHubLine)
	connectHubUnauthorized = i18n.S(i18n.KeyConnectHubUnauthorized)
	repairTitle = i18n.S(i18n.KeyRepairTitle)
	hubNeededText = i18n.S(i18n.KeyHubNeededText)
	hubNeededHint = i18n.S(i18n.KeyHubNeededHint)
	useHubTokenLabel = i18n.S(i18n.KeyUseHubToken)
	hubTokenSameNote = i18n.S(i18n.KeyHubTokenSameNote)

	groupConnection = i18n.S(i18n.KeyGroupConnection)
	groupAppearance = i18n.S(i18n.KeyGroupAppearance)
	groupLanguage = i18n.S(i18n.KeyGroupLanguage)
	groupAbout = i18n.S(i18n.KeyGroupAbout)
	hermesLabel = i18n.S(i18n.KeyHermesHeading)
	hubLabel = i18n.S(i18n.KeyHubHeading)
	hermesSectionName = i18n.S(i18n.KeyHermesSectionName)
	hubSectionName = i18n.S(i18n.KeyHubSectionName)
	hermesURLLabel = i18n.S(i18n.KeyHermesURLLabel)
	hermesTokenLabel = i18n.S(i18n.KeyHermesTokenLabel)
	hermesAuthLabel = i18n.S(i18n.KeyHermesAuthLabel)
	hermesUserLabel = i18n.S(i18n.KeyHermesUserLabel)
	hermesPassLabel = i18n.S(i18n.KeyHermesPassLabel)
	hubURLLabel = i18n.S(i18n.KeyHubURLLabel)
	hubTokenLabel = i18n.S(i18n.KeyHubTokenLabel)
	appearanceLabel = i18n.S(i18n.KeyGroupAppearance)
	appearanceSectionName = i18n.S(i18n.KeyAppearanceSectionName)
	languageSectionName = i18n.S(i18n.KeyLanguageSectionName)
	aboutSectionName = i18n.S(i18n.KeyAboutSectionName)
	aboutStoreLabel = i18n.S(i18n.KeyAboutStoreLabel)
	aboutChannelLabel = i18n.S(i18n.KeyAboutChannelLbl)
	aboutWebStore = i18n.S(i18n.KeyAboutWebStore)
	noChannelText = i18n.S(i18n.KeyAboutNoChannel)
	savedHermesText = i18n.S(i18n.KeySavedHermes)
	savedHubText = i18n.S(i18n.KeySavedHub)

	helpHermesURL = i18n.S(i18n.KeyHelpHermesURL)
	helpHermesToken = i18n.S(i18n.KeyHelpHermesToken)
	helpHermesAccount = i18n.S(i18n.KeyHelpHermesAccount)
	helpHubURL = i18n.S(i18n.KeyHelpHubURL)
	helpHubToken = i18n.S(i18n.KeyHelpHubToken)
	helpAboutIntro = i18n.S(i18n.KeyAboutIntro)

	authModeTokenSegment = i18n.S(i18n.KeyAuthTokenSegment)
	authModePasswordSegment = i18n.S(i18n.KeyAuthPasswordSegmnt)
	hermesAuthNote = i18n.S(i18n.KeyHermesAuthNote)
	hermesAuthIncomplete = i18n.S(i18n.KeyHermesAuthIncompl)

	themeBlackSegment = i18n.S(i18n.KeyThemeBlackSegment)
	themeWhiteSegment = i18n.S(i18n.KeyThemeWhiteSegment)
	themeGraySegment = i18n.S(i18n.KeyThemeGraySegment)

	appearanceNote = i18n.S(i18n.KeyAppearanceNote)
	appearanceNoteWeb = i18n.S(i18n.KeyAppearanceNoteWeb)
	languageNote = i18n.S(i18n.KeyLanguageNote)
	languageNoteWeb = i18n.S(i18n.KeyLanguageNoteWeb)
}

// langIndex is a locale's place in i18n.Locales (the picker's index, and what the
// state keeps) — the same shape themeIndex has for the palette.
func langIndex(l i18n.Locale) int {
	for i, candidate := range i18n.Locales() {
		if candidate == l {
			return i
		}
	}
	return 0
}

// langAt is the inverse: an index (clamped) back to a locale.
func langAt(i int) i18n.Locale {
	locales := i18n.Locales()
	if i < 0 || i >= len(locales) {
		return i18n.EN
	}
	return locales[i]
}

// langSegments is the picker's row, in i18n.Locales' order: index i here is
// langAt(i). The words are each language's own name — a person looking for their
// language finds it by reading it, not by translating "Chinese" from English.
func langSegments() []string {
	out := make([]string, 0, len(i18n.Locales()))
	for _, l := range i18n.Locales() {
		out = append(out, langName(l))
	}
	return out
}

// langName is a language's name in itself: "English", "简体中文". It is not in
// the catalogs on purpose — it is the same word in every language.
func langName(l i18n.Locale) string {
	if l == i18n.ZH {
		return langChineseSegment
	}
	return langEnglishSegment
}
