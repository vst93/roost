// Package i18n holds roost's own messages, in English and in Chinese.
//
// It is a plain map rather than a generated catalog so that the view package
// stays free of any framework: the window sets the language once at startup and
// every pure function above reads it. A message that is missing falls back to
// English and then to its key, so a new key never shows as a blank line.
package i18n

import (
	"fmt"
	"sync/atomic"
)

// Lang is a language roost speaks.
type Lang string

const (
	// EN is English, the source language.
	EN Lang = "en"
	// ZH is Simplified Chinese.
	ZH Lang = "zh-Hans"
)

var current atomic.Value

func init() { current.Store(EN) }

// Set chooses the language. It is safe to call from any goroutine.
func Set(l Lang) {
	if l != ZH {
		l = EN
	}
	current.Store(l)
}

// Get returns the language in use.
func Get() Lang {
	l, _ := current.Load().(Lang)
	if l == "" {
		return EN
	}
	return l
}

// S says the message of key in the current language.
func S(key string) string {
	lang := Get()
	if m, ok := messages[lang]; ok {
		if v, ok := m[key]; ok {
			return v
		}
	}
	if v, ok := messages[EN][key]; ok {
		return v
	}
	return key
}

// N says a message that carries a count. A message with a "one" form uses it
// when n is 1; otherwise it is formatted with n.
func N(key string, n int) string {
	lang := Get()
	table := messages[lang]
	if table == nil {
		table = messages[EN]
	}
	if n == 1 {
		if v, ok := table[key+".one"]; ok {
			return v
		}
	}
	v, ok := table[key]
	if !ok {
		if v, ok = messages[EN][key]; !ok {
			return fmt.Sprintf("%s(%d)", key, n)
		}
	}
	return fmt.Sprintf(v, n)
}

var messages = map[Lang]map[string]string{
	EN: en,
	ZH: zh,
}

var en = map[string]string{
	"remote.confirmClear": "Clear credentials",
	"remote.credentialsHint": "Empty fields keep saved credentials. Clear saved credentials before switching authentication methods.",
	"remote.clearCredentials": "Clear saved credentials",
	"remote.clearCredentialsHint": "Remove token, account and password from roost’s keychain entries and clear this form. Enabled sources reconnect; retained queues stay paused.",
	"remote.credentialsLeft": "Connection removed, but keychain cleanup failed. Some saved credentials may remain in roost’s system keychain entries.",

	"remote.title": "Remote sources",
	"remote.advanced": "Advanced local",
	"remote.add": "Add remote source",
	"remote.addAdvanced": "Add manual source",
	"remote.noSaved": "No saved sources in this section.",
	"remote.intro": "Configure each existing remote Hermes service by address and its required authentication. Remote networks are never scanned. Existing configurations keep their identity and credentials.",
	"remote.advancedHint": "For non-standard local addresses or read-only Codex/Claude history. Prefer Local services for standard Hermes and herdr installations. This does not start runtimes or create tunnels.",
	"remote.addressHint": "Use the service URL, preferably HTTPS. Use the authentication fields below, not secrets in the URL. An existing local tunnel may use a loopback URL.",
	"remote.invalidAddress": "Enter an http:// or https:// service URL with a host, without embedded credentials, query parameters or fragments.",
	"remote.removeHint": "Remove this roost connection only. The service and local drafts remain; queued messages will not be sent.",

	"local.credentialsReview": "Credential save could not be rolled back completely. Access settings were not changed; review credentials before reconnecting.",
	"local.title": "Local services",
	"local.intro": "Choose which running services roost may connect to. Discovery does not read conversations.",
	"local.name": "Local",
	"local.scanning": "Checking known local endpoints…",
	"local.rescan": "Discover again",
	"local.empty": "No local endpoints found. Start your runtime independently, then discover again, or use an advanced address.",
	"local.enable": "Enable access",
	"local.disable": "Disable access",
	"local.enabled": "Access enabled",
	"local.disabled": "Access disabled",
	"local.existing": "Already configured · manual source",
	"local.configure": "Settings & authentication",
	"local.reachable": "Endpoint reachable · not a session or capability check",
	"local.auth": "Endpoint requires authentication · enable, then authorize in settings",
	"local.denied": "Endpoint denied discovery · access permissions need review",
	"local.unavailable": "Unavailable at last check · no service started by roost",
	"local.unrecognized": "Response not recognized · use settings to check this endpoint",
	"local.unchecked": "Not checked in this pass",
	"local.boundary": "Disabling only stops roost access, not the service. Drafts stay; retained queues need review and resume. Requests already sent cannot be recalled. Other sources reconnect conservatively.",
	"local.advanced": "Advanced · manual address",
	"local.saveFailed": "Could not save access. Nothing was enabled or disabled; retained queues may be paused.",
	"local.credentialsFailed": "Could not save credentials in the system keychain. The form is kept; no reconnection was started.",

	"source.auth": "Authentication rejected",
	"source.authHint": "The server returned 401. Check the saved credentials, then save to reconnect.",
	"source.denied": "Access denied",
	"source.deniedHint": "The server returned 403. Check account access and runtime policy; an expired token is only one possible cause.",
	"source.server": "Runtime request failed",
	"source.serverHint": "The server returned an error. Check its own status, then retry; roost will not start it.",
	"source.unknown": "Connection error · cause unknown",
	"source.unknownHint": "No reliable cause was provided. Check the source settings and runtime, then retry.",
	"source.timeout": "Request timed out",
	"source.timeoutHint": "The request exceeded its deadline. Check the source, then retry.",
	"source.unreachable": "Source unreachable",
	"source.unreachableHint": "Check the address, network or local socket and whether your runtime is available.",
	"source.missing": "Source path not found",
	"source.missingHint": "Check the configured socket or history path in settings.",
	"source.unsupported": "Capability unavailable",
	"source.unsupportedHint": "This source cannot perform that operation. Use its own runtime; no substitute channel is chosen.",
	"source.savedConnection": "Saved connection",
	"source.retrying": "Checking connection…",
	"source.retry": "Retry connection",
	"source.retryHint": "Retry uses saved settings and reads the session list. Retained queues are paused before retry; it does not test unsaved edits.",
	"source.connectingHint": "Waiting for the source list. No agent is being started.",
	"source.capabilities": "Declared capabilities, not a health check",
	"source.noScreen": "Original terminal snapshot is not available from this source.",
	"source.capsUnknown": "Capabilities are unknown until the adapter is available. Save corrected settings to reconnect.",
	"source.localState": "Local drafts: %d · queued messages: %d · held: %d",
	"source.retainedHint": "Loaded history is cached, not live. Local drafts are kept; paused or uncertain deliveries still need explicit review and resume.",
	"source.privacyHint": "Raw error bodies and connection URLs are omitted here to avoid exposing credentials.",
	"source.testChanged": "Fields changed during the check. Test again before saving.",
	"source.testPassed": "Read check passed · not a send test",

	"palette.sessionMatch": "Session information",
	"palette.messageMatch": "Message · %s",
	"palette.noMessageID": "Text result · no message ID",

	"header.back": "Back to sessions",
	"terminal.copy": "Copy snapshot",
	"terminal.copyFailed": "Could not copy the snapshot.",
	"terminal.source": "Source · %s",
	"terminal.target": "Target · %s",
	"terminal.workspace": "Workspace · %s",
	"terminal.refreshing": "Refreshing… the previous snapshot remains below.",
	"terminal.readFailed": "Snapshot read failed. Retry or return to chat.",
	"terminal.refreshFailed": "Refresh failed. Showing the previous snapshot.",
	"terminal.cached": "Cached snapshot · not updated",

	"search.locating": "Loading match…",
	"search.historyFailed": "History could not be loaded. Retry loading it, then use Enter to find the query.",
	"search.resultMissing": "No matching message in the loaded history. The result may only match session details or history not loaded here.",
	"search.resultFallback": "The result ID is not in this snapshot. Showing the first text match instead.",
	"search.exactResult": "Located the source’s message ID; its text does not contain this exact query.",
	"search.resultMarker": "Search result message",

	"sidebar.pin": "Pin in this group",
	"sidebar.unpin": "Unpin",
	"sidebar.pinned": "Pinned",
	"sidebar.hasDraft": "Has draft",
	"sidebar.pinSaveFailed": "Could not save the pin.",

	"queue.view": "View",
	"queue.viewItem": "View queued message %d",
	"queue.detailTitle": "Queued message",
	"queue.itemNumber": "Queued message %d",
	"queue.itemChanged": "The queue changed. Close and reopen the item before editing or removing it.",
	"queue.remove": "Remove…",
	"queue.confirmRemove": "Remove from queue",
	"queue.removeWarning": "Remove only this local queued message? Your draft stays unchanged. This cannot undo delivery to the runtime. Removing the first message pauses those behind it.",
	"queue.removed": "Removed from queue. Your draft was not changed.",
	"composer.addQueue": "Add to queue",
	"composer.queuePausedHint": "Enter adds to the paused queue · Resume separately",
	"composer.queueUncertainHint": "Enter adds to the queue · Check the uncertain delivery before resuming",
	"composer.queueWaitHint": "Enter queues · Waiting for the next turn; confirm if it was missed",
	"composer.queueSendingHint": "Enter queues behind the message being sent",
	"composer.queueUnknownHint": "Enter queues · Delivery waits for a confirmed idle state",
	"composer.queueOrderHint": "Enter adds to the end of this session’s queue",

	"terminal.original": "Original terminal snapshot",
	"terminal.back": "Back to chat",
	"terminal.unsupported": "This source does not expose an original terminal screen. Use its own runtime; no local shell will be opened here.",
	"terminal.targetChanged": "The workspace changed. Close this view and explicitly select the intended pane again.",
	"terminal.localDirMissing": "The directory is not available on this machine",
	"terminal.snapshotHint": "Read-only screen excerpt, possibly including recent scrollback. Refresh manually; no keyboard input or terminal focus changes.",
	"terminal.noWorkspace": "This runtime addresses terminals directly and exposes no separate workspace ID.",
	"terminal.loading": "Reading the selected terminal…",
	"terminal.gone": "This target is no longer in the source list. Return to chat and select an available session.",
	"terminal.readAt": "Last successful read: %s · not a live terminal",
	"terminal.truncated": "The runtime returned a truncated excerpt.",
	"terminal.empty": "The terminal returned an empty screen.",

	"queue.saveFailed": "Local save failed; this action was not saved.",
	"queue.sending": "Sending the first message…",
	"queue.uncertain": "Delivery is unconfirmed. Automatic sending is paused; check the runtime before resending.",
	"queue.paused": "Queue paused. Resume only when you are ready.",
	"queue.offline": "Waiting for this source to reconnect.",
	"queue.waitTurn": "Waiting for the next turn to be observed. If it already ended, confirm before continuing.",
	"queue.waitQuiet": "Waiting for a confirmed idle state and all pending questions to be answered.",
	"queue.ready": "Queued in order; waiting to send.",
	"queue.resumeWarning": "Check the original runtime: a failed or interrupted request may already have arrived. Resume may send it again. Your current draft will not change.",
	"queue.confirmResume": "I checked — resume",
	"queue.resume": "Resume…",
	"queue.pause": "Pause queue",

	"search.previous": "Previous matching message (Shift+Enter)",
	"search.next": "Next matching message (Enter)",
	"search.messages": "%d matching messages",
	"search.current": "Current matching message",

	"ask.submitting": "Submitting answer…",
	"ask.retryHint": "Your answer is kept. You can try submitting again.",
	"ask.unavailable": "Answer this request in the original runtime.",
	"ask.multiUnsupported": "Multiple selections are not supported here yet. Answer in the original runtime.",
	"queue.showAll": "Show all",
	"queue.collapse": "Collapse",
	"queue.keepDraft": "Send or clear your current draft before taking a message back.",
	"composer.queue": "Queue",
	"composer.queueHint": "Enter to queue · Sent after the current turn",

	"sidebar.allSources": "All sources",
	"sidebar.sourceFilter": "Filter by source",
	"sidebar.filter": "Filter sessions",
	"sidebar.filterHint": "Title, project or agent…",
	"sidebar.all": "All",
	"sidebar.unread": "Unread",
	"sidebar.nextNeeds": "Next needing attention · %d",
	"sidebar.nextNeedsLabel": "Next session needing attention",
	"sidebar.noNeeds": "No sessions need your attention.",
	"sidebar.noMatches": "No sessions match these filters.",
	"sidebar.clearFilters": "Clear filters",

	"preview.title": "Live preview",
	"preview.hint": "Latest output excerpt · separate from saved history",
	"preview.syncing": "Waiting for the next history refresh…",
	"composer.offlineHint": "Connection unavailable. Your draft is kept. Retry or check the source in Settings.",
	"event.lines": "%d lines",
	// Sections
	"bucket.needsYou": "Needs you",
	"bucket.working":  "Working",
	"bucket.done":     "Recent",
	"sidebar.draft": "Draft",
	"sidebar.failed": "Not sent",

	// Sessions
	"session.untitled":     "Untitled session",
	"session.messages":     "%d msgs",
	"session.pending":      "%d waiting",
	"session.pending.one":  "1 waiting",
	"session.empty":        "No sessions yet",
	"session.emptyHint":    "Connect a source to see its sessions here.",
	"session.noneSelected": "Choose a session",
	"session.noneHint":     "Pick one from the sidebar to read it, and to answer what is waiting.",

	// Time
	"time.now":     "now",
	"time.minutes": "%dm",
	"time.hours":   "%dh",
	"time.days":    "%dd",

	// Roles and events
	"role.you":       "You",
	"role.agent":     "Agent",
	"role.system":    "System",
	"event.tool":     "Tool",
	"event.writing":        "still writing…",
	"event.thinking": "Thinking",
	"event.error":    "Error",
	"event.notice":   "Notice",
	"event.expand":   "Show more",
	"event.collapse": "Show less",
	"event.copy":     "Copy",

	// Empty, loading and failed states
	"state.loadingTitle": "Reading the transcript…",
	"state.loadingBody":  "A long conversation can take a moment.",
	"state.emptyTitle":   "This session has no messages yet",
	"state.emptyBody":    "Say something below and it starts here.",
	"state.emptyReadonlyBody": "No messages were found in this read-only history.",
	"state.noSourceTitle": "No source is connected",
	"state.noSourceBody": "Open Settings to discover local services or configure a remote source. roost never starts a runtime for you.",
	"state.addSource":     "Add a source",
	"state.connectingTitle": "Connecting to %s…",
	"state.connectingBody":  "roost is reading this source's session list. If the service is not running, start it yourself; roost never starts one for you.",
	"state.offlineTitle":    "Can't reach %s",
	"state.offlineBody":     "Check that the service is running and its address and credentials are correct, then retry. roost never starts it for you.",
	"state.openSettings":    "Open settings",
	"state.noSessionsTitle": "No sessions yet",
	"state.noSessionsBody":  "This source is connected and has not reported any sessions. Start one in the agent itself and it appears here.",

	// Status
	"status.working": "working",
	"status.blocked": "needs you",
	"status.done":    "done",

	// Composer
	"composer.placeholder": "Reply to the agent…",
	"composer.readonly":    "This connection is read-only",
	"composer.readonlyHint": "roost reads this history and never writes to it. Reply through a herdr pane, or connect Hermes to answer here.",
	"composer.answerFirst": "Answer what is waiting first",
	"composer.answerFirstPlaceholder": "You can still type; it will be queued",
	"composer.send":        "Send",
	"composer.stop":        "Stop",
	"composer.label":       "Message",
	"search.label":         "Search the conversation",
	"composer.hint":        "Enter to send · Shift+Enter for a new line",

	// Asks
	"ask.title":     "Waiting on you",
	"ask.approval":  "Approval needed",
	"ask.clarify":   "Question",
	"ask.secret":    "Input needed",
	"ask.answer":    "Answer",
	"ask.cancel":    "Dismiss",
	"ask.secretHint": "This is not echoed back into the transcript.",
	"ask.badge": "needs you",

	// Capabilities
	"cap.read":    "read",
	"cap.send":    "reply",
	"cap.approve": "approve",
	"cap.stop":    "stop",
	"cap.search":  "search",
	"cap.missing": "no",

	// Header and actions
	"header.refresh":  "Refresh",
	"header.settings": "Settings",
	"header.search":   "Search",
	"header.new":      "New session",
	"header.more":     "More",
	"action.retry":    "Retry",
	"action.dismiss":  "Dismiss",
	"action.copy":     "Copy",
	"action.copyText": "Copy text",
	"action.terminal": "Original terminal snapshot",
	"action.markRead": "Mark as read",

	// Settings
	"settings.title":       "Settings",
	"settings.sources":     "Sources",
	"settings.appearance":  "Appearance",
	"settings.language":    "Language",
	"settings.addSource":   "Add source",
	"settings.editSource":  "Edit source",
	"settings.name":        "Name",
	"settings.kind":        "Kind",
	"settings.addr":        "Address",
	"settings.token":       "Token",
	"settings.user":        "Username",
	"settings.pass":        "Password",
	"settings.test":        "Test connection",
	"settings.testing":     "Testing…",
	"settings.save":        "Save",
	"settings.cancel":      "Cancel",
	"settings.delete":      "Remove",
	"settings.done":        "Done",
	"settings.theme":       "Theme",
	"settings.themeSystem": "System",
	"settings.themeDark":   "Dark",
	"settings.themeLight":  "Light",
	"settings.density":     "Density",
	"settings.noSources":   "No manual sources yet.",
	"settings.caps":        "This connection can",
	"settings.sectionConnection": "Connection",
	"settings.sectionAuth":       "Authentication",
	"settings.orAccount":         "or sign in with an account",
	"settings.readonly":    "Read-only",
	"settings.notifications": "Notifications when an agent needs you",
	"settings.addrHint":    "https://hermes.example.com, or a socket path for a local runtime",
	"settings.tokenHint":   "Stored in the system keychain, never in a file",

	// Connection states
	"conn.connected":   "Connected",
	"conn.connecting":  "Connecting…",
	"conn.offline":     "Offline",
	"conn.error":       "Connection failed",
	"conn.hint":        "roost does not start or manage agents. Start the service yourself, then retry.",
	"conn.retry":       "Retry",
	"conn.demo":        "Demo data",
	"conn.demoHint":    "This is a preview with sample sessions. Add a source in Settings to use your own.",

	// Errors
	"error.title":     "Something went wrong",
	"error.dismiss":   "Dismiss",
	"error.offline":   "The runtime is not reachable.",
	"error.unauth":    "The runtime refused these credentials.",
	"error.notFound":  "That session is gone.",
	"error.copy":      "Copy error",
	"error.hermesDown":     "roost does not start Hermes. Start your own instance, then retry:",
	"error.herdrDown":      "roost does not start herdr. Start your own TUI, then retry:",
	"error.herdrCoreDown":  "roost does not start herdr-core. Start your own core, then retry:",
	"error.timeout":        "The runtime did not answer in time. It may be busy, or the network may be down.",

	// Search
	"search.placeholder": "Search this transcript",
	"search.none":        "No matches",
	"search.count":       "%d of %d",
	"search.all":         "All sources",
	"search.noResults":   "Nothing matched.",

	// Row menu and toasts
	"menu.open":         "Open",
	"menu.copyID":       "Copy session ID",
	"menu.copyTitle":    "Copy title",
	"menu.terminalHere": "Open a local auxiliary shell here (not the agent terminal)",
	"menu.refreshSource": "Refresh this source",
	"toast.copied":      "Copied",
	"queue.added":       "Queued: it will be sent when the agent finishes this turn",
	"queue.take":        "Take it back",
	"queue.title":       "Waiting to be sent",
	"queue.more":        "and more after it",

	// Chat
	"chat.latest":     "Jump to the latest",
	"chat.unread":     "%d new",
	"chat.unread.one": "1 new",

	// Tray
	"tray.open":    "Open roost",
	"tray.waiting": "An agent needs you",
	"tray.unread":  "New activity",

	// Phone tabs
	"tab.sessions": "Sessions",
	"tab.chat":     "Chat",
	"tab.settings": "Settings",

	// New session
	"new.title":     "New session",
	"new.source":    "On",
	"new.cwd":       "Directory",
	"new.cwdHint":   "Where the agent should run; empty for its default",
	"new.first":     "First message",
	"new.firstHint": "Optional: start by asking something",
	"new.start":     "Start",
	"new.none":      "No connected source can start a session.",

	// Palette
	"palette.title":     "Search everything",
	"palette.placeholder": "Search sessions and transcripts…",
	"palette.searching": "Searching…",
	"palette.none":      "Nothing matched.",
	"palette.hint":      "Type to search every session of every source.",
	"palette.failed":    "Some sources could not be searched",
	"palette.openSession": "Open the session",

	// Terminal
	"terminal.title":  "Local auxiliary shell · not the agent terminal",
	"terminal.close":  "Close terminal",
	"terminal.failed": "The local auxiliary shell could not start",
	"terminal.hint":   "roost loads Ghostty's terminal emulator at run time; the first start downloads it once. A firewall that blocks that download is the usual cause.",
}

var zh = map[string]string{
	"remote.confirmClear": "清除凭据",
	"remote.credentialsHint": "留空会保留已存凭据。切换认证方式前，请先清除已存凭据。",
	"remote.clearCredentials": "清除已存凭据",
	"remote.clearCredentialsHint": "删除 roost 钥匙串中该来源的令牌、账号和密码，并清空本表单。已开启来源会重连，保留队列保持暂停。",
	"remote.credentialsLeft": "连接已移除，但钥匙串清理失败。roost 的系统钥匙串条目可能仍保留部分凭据。",

	"remote.title": "远端来源",
	"remote.advanced": "高级本地配置",
	"remote.add": "添加远端来源",
	"remote.addAdvanced": "添加手工来源",
	"remote.noSaved": "此分类暂无已保存来源。",
	"remote.intro": "逐项填写已有远端 Hermes 服务地址及必要认证。不会扫描远端网络，既有配置保留原身份与凭据。",
	"remote.advancedHint": "用于非标准本机地址或 Codex / Claude 只读历史。标准 Hermes 与 herdr 优先使用本地服务。此入口不启动运行时或创建隧道。",
	"remote.addressHint": "填写服务 URL，优先使用 HTTPS。凭据请填在下方认证栏，不要写入 URL。已有本地隧道可使用回环地址。",
	"remote.invalidAddress": "请输入含主机名的 http:// 或 https:// 服务地址，不要内嵌凭据、查询参数或片段。",
	"remote.removeHint": "仅移除这条 roost 连接，不关闭服务。本地草稿保留，队列不会发送。",

	"local.credentialsReview": "凭据保存未能完整回滚。接入设置未改变；重连前请核对凭据。",
	"local.title": "本地服务",
	"local.intro": "选择允许 roost 接入的已有服务。发现过程不读取会话。",
	"local.name": "本机",
	"local.scanning": "正在检查已知本机端点…",
	"local.rescan": "重新探索",
	"local.empty": "未发现本地端点。请自行启动运行时后重新探索，或使用高级地址配置。",
	"local.enable": "开启接入",
	"local.disable": "停用接入",
	"local.enabled": "已开启接入",
	"local.disabled": "已停用接入",
	"local.existing": "已有手工配置",
	"local.configure": "设置与认证",
	"local.reachable": "端点可达 · 尚未检查会话或能力",
	"local.auth": "端点需要认证 · 开启后在设置中授权",
	"local.denied": "端点拒绝发现请求 · 请检查访问权限",
	"local.unavailable": "上次检查不可用 · roost 不会替你启动服务",
	"local.unrecognized": "无法识别响应 · 请在设置中检查此端点",
	"local.unchecked": "本次尚未检查",
	"local.boundary": "停用仅断开 roost，不停止服务。草稿保留，队列须核对后恢复；已发请求无法撤回。其他来源也会保守重连。",
	"local.advanced": "高级 · 手工地址",
	"local.saveFailed": "无法保存接入状态，未开启或停用来源；保留队列可能已暂停。",
	"local.credentialsFailed": "无法将凭据保存到系统钥匙串。表单已保留，尚未重连。",

	"source.auth": "认证被拒绝",
	"source.authHint": "服务返回 401。请检查已保存凭据，保存后重连。",
	"source.denied": "访问被拒绝",
	"source.deniedHint": "服务返回 403。请检查账户权限与运行时策略；令牌过期只是可能原因之一。",
	"source.server": "运行时请求失败",
	"source.serverHint": "服务返回错误。请检查运行时自身状态后重试；roost 不会启动服务。",
	"source.unknown": "连接错误 · 原因未知",
	"source.unknownHint": "未获得可确认的原因。请检查来源设置与运行时后重试。",
	"source.timeout": "请求超时",
	"source.timeoutHint": "请求超出等待时限。请检查来源后重试。",
	"source.unreachable": "无法连接来源",
	"source.unreachableHint": "请检查地址、网络或本地 socket，并确认运行时可用。",
	"source.missing": "来源路径不存在",
	"source.missingHint": "请在设置中检查 socket 或历史文件路径。",
	"source.unsupported": "能力不可用",
	"source.unsupportedHint": "此来源无法执行该操作。请回原运行时处理；不会改用其他通道。",
	"source.savedConnection": "已保存的连接",
	"source.retrying": "正在检查连接…",
	"source.retry": "重试连接",
	"source.retryHint": "重试使用已保存设置读取会话列表，并先暂停保留队列；不会测试尚未保存的修改。",
	"source.connectingHint": "正在等待来源会话列表；不会启动 agent。",
	"source.capabilities": "声明的能力，非健康检查",
	"source.noScreen": "此来源未提供原终端快照。",
	"source.capsUnknown": "适配器尚不可用，能力未知。修正设置并保存后重连。",
	"source.localState": "本地草稿：%d · 排队消息：%d · 暂停/待确认：%d",
	"source.retainedHint": "已加载历史为缓存，非实时内容。本地草稿保留；暂停或投递不确定的队列仍需核对后主动恢复。",
	"source.privacyHint": "此处不展示原始错误正文和连接 URL，避免泄露凭据。",
	"source.testChanged": "检查期间字段已修改，请重新测试后再保存。",
	"source.testPassed": "读取检查通过 · 未测试发送",

	"palette.sessionMatch": "会话信息匹配",
	"palette.messageMatch": "正文消息 · %s",
	"palette.noMessageID": "正文结果 · 未提供消息标识",

	"header.back": "返回会话列表",
	"terminal.copy": "复制快照",
	"terminal.copyFailed": "快照复制失败。",
	"terminal.source": "来源 · %s",
	"terminal.target": "目标 · %s",
	"terminal.workspace": "Workspace · %s",
	"terminal.refreshing": "正在刷新，下面仍是上次快照。",
	"terminal.readFailed": "快照读取失败，可重试或返回聊天。",
	"terminal.refreshFailed": "刷新失败，下面保留的是上次快照。",
	"terminal.cached": "缓存快照 · 尚未更新",

	"search.locating": "正在加载命中内容…",
	"search.historyFailed": "历史加载失败。重试加载后，可按 Enter 查找关键词。",
	"search.resultMissing": "已加载历史中没有匹配消息；结果可能仅匹配会话信息，或位于尚未加载的历史中。",
	"search.resultFallback": "当前快照中没有该结果的消息标识，已定位到首条文本匹配。",
	"search.exactResult": "已定位来源提供的消息标识；该消息文本不包含当前关键词。",
	"search.resultMarker": "搜索结果消息",

	"sidebar.pin": "在当前分组置顶",
	"sidebar.unpin": "取消置顶",
	"sidebar.pinned": "已置顶",
	"sidebar.hasDraft": "有草稿",
	"sidebar.pinSaveFailed": "置顶状态保存失败。",

	"queue.view": "查看",
	"queue.viewItem": "查看第 %d 条排队消息",
	"queue.detailTitle": "排队消息",
	"queue.itemNumber": "第 %d 条排队消息",
	"queue.itemChanged": "队列已变化，请关闭后重新打开目标消息，再编辑或移除。",
	"queue.remove": "移除…",
	"queue.confirmRemove": "从队列移除",
	"queue.removeWarning": "只移除这条本地排队消息？当前草稿不会改变，也无法撤销已经送达运行时的内容。移除队首后，后续消息会暂停。",
	"queue.removed": "已从队列移除，当前草稿未改变。",
	"composer.addQueue": "加入队列",
	"composer.queuePausedHint": "Enter 加入已暂停的队列 · 需另行恢复",
	"composer.queueUncertainHint": "Enter 加入队列 · 恢复前请先核对未确认的投递",
	"composer.queueWaitHint": "Enter 排队 · 等待观察到下一轮；若已结束请确认恢复",
	"composer.queueSendingHint": "Enter 加到正在发送的消息之后",
	"composer.queueUnknownHint": "Enter 排队 · 确认空闲后才会投递",
	"composer.queueOrderHint": "Enter 加到当前会话队列末尾",

	"terminal.original": "原终端快照",
	"terminal.back": "返回聊天",
	"terminal.unsupported": "此来源未提供原终端屏幕读取能力，请回原运行时查看；这里不会自动打开本地 shell。",
	"terminal.targetChanged": "workspace 已变化。请关闭此视图，重新明确选择目标 pane。",
	"terminal.localDirMissing": "此目录在本机不可用",
	"terminal.snapshotHint": "只读屏幕节选，可能包含最近滚屏。手动刷新；不发送按键、不切换原终端焦点。",
	"terminal.noWorkspace": "此运行时通过 terminal 地址定位，未提供独立 workspace ID。",
	"terminal.loading": "正在读取所选终端…",
	"terminal.gone": "目标已不在来源列表中，请返回聊天后选择可用会话。",
	"terminal.readAt": "上次成功读取：%s · 非实时终端",
	"terminal.truncated": "运行时返回的节选已被截断。",
	"terminal.empty": "终端返回了空屏幕。",

	"queue.saveFailed": "本地保存失败，本次操作未保存。",
	"queue.sending": "正在发送队首消息…",
	"queue.uncertain": "无法确认投递结果，已暂停自动发送；请先核对运行时，避免重复投递。",
	"queue.paused": "队列已暂停，可在确认后恢复。",
	"queue.offline": "等待此来源恢复连接。",
	"queue.waitTurn": "等待观察到下一轮运行；若该轮已经结束，请确认后继续。",
	"queue.waitQuiet": "等待确认空闲，且待回答请求均已处理。",
	"queue.ready": "将按顺序发送。",
	"queue.resumeWarning": "请先核对原运行时：失败或中断的请求可能已经送达，恢复可能重复发送。当前草稿不会改变。",
	"queue.confirmResume": "已核对，恢复发送",
	"queue.resume": "恢复…",
	"queue.pause": "暂停队列",

	"search.previous": "上一条匹配消息（Shift+Enter）",
	"search.next": "下一条匹配消息（Enter）",
	"search.messages": "%d 条匹配消息",
	"search.current": "当前匹配消息",

	"ask.submitting": "正在提交回答…",
	"ask.retryHint": "回答已保留，可以重新提交。",
	"ask.unavailable": "请在原运行时中回答这条请求。",
	"ask.multiUnsupported": "暂不支持提交多选答案，请在原运行时中回答。",
	"queue.showAll": "查看全部",
	"queue.collapse": "收起",
	"queue.keepDraft": "请先发送或清空当前草稿，再取回排队消息。",
	"composer.queue": "排队",
	"composer.queueHint": "Enter 排队 · 当前轮次结束后发送",

	"sidebar.allSources": "全部来源",
	"sidebar.sourceFilter": "按来源筛选",
	"sidebar.filter": "筛选会话",
	"sidebar.filterHint": "标题、项目或 agent…",
	"sidebar.all": "全部",
	"sidebar.unread": "未读",
	"sidebar.nextNeeds": "下一条待处理 · %d",
	"sidebar.nextNeedsLabel": "打开下一条待处理会话",
	"sidebar.noNeeds": "没有需要处理的会话。",
	"sidebar.noMatches": "没有符合筛选条件的会话。",
	"sidebar.clearFilters": "清除筛选",

	"preview.title": "实时预览",
	"preview.hint": "最新输出节选 · 不属于已保存的对话历史",
	"preview.syncing": "等待下一次历史刷新…",
	"composer.offlineHint": "连接不可用，草稿会保留。请重试或在设置中检查来源。",
	"event.lines": "%d 行",
	"bucket.needsYou": "等你处理",
	"bucket.working":  "进行中",
	"bucket.done":     "最近会话",
	"sidebar.draft": "草稿",
	"sidebar.failed": "未发送",

	"session.untitled":     "未命名会话",
	"session.messages":     "%d 条",
	"session.pending":      "%d 项待处理",
	"session.pending.one":  "1 项待处理",
	"session.empty":        "还没有会话",
	"session.emptyHint":    "在设置里添加一个来源，它的会话就会出现在这里。",
	"session.noneSelected": "选择一个会话",
	"session.noneHint":     "从左侧挑一个，读它的记录，回答它等你回答的问题。",

	"time.now":     "刚刚",
	"time.minutes": "%d 分钟",
	"time.hours":   "%d 小时",
	"time.days":    "%d 天",

	"role.you":       "你",
	"role.agent":     "Agent",
	"role.system":    "系统",
	"event.tool":     "工具",
	"event.writing":        "还在写…",
	"event.thinking": "思考",
	"event.error":    "错误",
	"event.notice":   "提示",
	"event.expand":   "展开",
	"event.collapse": "收起",
	"event.copy":     "复制",

	"state.loadingTitle": "正在读取对话…",
	"state.loadingBody":  "很长的对话需要一点时间。",
	"state.emptyTitle":   "这个会话还没有消息",
	"state.emptyBody":    "在下面说点什么，它从这里开始。",
	"state.emptyReadonlyBody": "这段只读历史中没有消息。",
	"state.noSourceTitle": "还没有连接任何来源",
	"state.noSourceBody": "在设置中发现本地服务或配置远端来源。roost 不会替你启动运行时。",
	"state.addSource":     "添加来源",
	"state.connectingTitle": "正在连接 %s…",
	"state.connectingBody":  "正在读取这个来源的会话列表。如果服务没在运行，请自己启动——roost 不会替你启动。",
	"state.offlineTitle":    "连不上 %s",
	"state.offlineBody":     "请确认服务已运行，并检查地址和凭据后重试。roost 不会替你启动服务。",
	"state.openSettings":    "打开设置",
	"state.noSessionsTitle": "还没有会话",
	"state.noSessionsBody":  "这个来源已经连上，只是它还没有报告任何会话。在 agent 那边开一个，这里就会出现。",

	"status.working": "进行中",
	"status.blocked": "等你处理",
	"status.done":    "已完成",

	"composer.placeholder": "回复 agent…",
	"composer.readonly":    "这个连接是只读的",
	"composer.readonlyHint": "roost 只读这段历史，从不写入。要回复请经已有的 herdr pane，或接入 Hermes 在这里直接回答。",
	"composer.answerFirst": "先回答等你处理的问题",
	"composer.answerFirstPlaceholder": "也可以先写，会排队等你处理完",
	"composer.send":        "发送",
	"composer.stop":        "停止",
	"composer.label":       "消息",
	"search.label":         "搜索对话",
	"composer.hint":        "Enter 发送 · Shift+Enter 换行",

	"ask.title":      "等你处理",
	"ask.approval":   "需要批准",
	"ask.clarify":    "需要回答",
	"ask.secret":     "需要输入",
	"ask.answer":     "回答",
	"ask.cancel":     "先不管",
	"ask.secretHint": "这段内容不会写回会话记录。",
	"ask.badge": "等你处理",

	"cap.read":    "读取",
	"cap.send":    "回复",
	"cap.approve": "批准",
	"cap.stop":    "停止",
	"cap.search":  "搜索",
	"cap.missing": "缺少",

	"header.refresh":  "刷新",
	"header.settings": "设置",
	"header.search":   "搜索",
	"header.new":      "新会话",
	"header.more":     "更多",
	"action.retry":    "重试",
	"action.dismiss":  "忽略",
	"action.copy":     "复制",
	"action.copyText": "复制文本",
	"action.terminal": "原终端快照",
	"action.markRead": "标记已读",

	"settings.title":       "设置",
	"settings.sources":     "来源",
	"settings.appearance":  "外观",
	"settings.language":    "语言",
	"settings.addSource":   "添加来源",
	"settings.editSource":  "编辑来源",
	"settings.name":        "名称",
	"settings.kind":        "类型",
	"settings.addr":        "地址",
	"settings.token":       "令牌",
	"settings.user":        "用户名",
	"settings.pass":        "密码",
	"settings.test":        "测试连接",
	"settings.testing":     "测试中…",
	"settings.save":        "保存",
	"settings.cancel":      "取消",
	"settings.delete":      "移除",
	"settings.done":        "完成",
	"settings.theme":       "主题",
	"settings.themeSystem": "跟随系统",
	"settings.themeDark":   "深色",
	"settings.themeLight":  "浅色",
	"settings.density":     "密度",
	"settings.noSources":   "暂无手工配置来源。",
	"settings.caps":        "这个连接可以",
	"settings.sectionConnection": "连接",
	"settings.sectionAuth":       "认证",
	"settings.orAccount":         "或用账号登录",
	"settings.readonly":    "只读",
	"settings.notifications": "agent 需要你时通知我",
	"settings.addrHint":    "https://hermes.example.com，本地运行时填 socket 路径",
	"settings.tokenHint":   "保存在系统钥匙串里，不写进文件",

	"conn.connected":  "已连接",
	"conn.connecting": "连接中…",
	"conn.offline":    "离线",
	"conn.error":      "连接失败",
	"conn.hint":       "roost 不启动也不管理 agent。请自己启动服务后重试。",
	"conn.retry":      "重试",
	"conn.demo":       "演示数据",
	"conn.demoHint":   "这是带示例会话的预览。在设置里添加来源就能用你自己的。",

	"error.title":    "出错了",
	"error.dismiss":  "知道了",
	"error.offline":  "连不上这个运行时。",
	"error.unauth":   "运行时拒绝了这个凭据。",
	"error.notFound": "这个会话已经不在了。",
	"error.copy":     "复制错误",
	"error.hermesDown":    "roost 不会启动 Hermes。请先起你自己的实例，然后重试：",
	"error.herdrDown":     "roost 不会启动 herdr。请先起你自己的 TUI，然后重试：",
	"error.herdrCoreDown": "roost 不会启动 herdr-core。请先起你自己的 core，然后重试：",
	"error.timeout":       "运行时没有按时回应。它可能在忙，或者网络断了。",

	"search.placeholder": "在正文里搜索",
	"search.none":        "没有匹配",
	"search.count":       "第 %d / %d",
	"search.all":         "所有来源",
	"search.noResults":   "没有匹配的内容。",

	"menu.open":         "打开",
	"menu.copyID":       "复制会话 ID",
	"menu.copyTitle":    "复制标题",
	"menu.terminalHere": "在此打开本地辅助 shell（非 agent 终端）",
	"menu.refreshSource": "刷新这个来源",
	"toast.copied":      "已复制",
	"queue.added":       "已排队：这一轮结束后自动发出",
	"queue.take":        "取回",
	"queue.title":       "等待发送",
	"queue.more":        "后面还有",

	"chat.latest": "回到最新",
	"chat.unread":     "%d 条新消息",
	"chat.unread.one": "1 条新消息",

	"tray.open":    "打开 roost",
	"tray.waiting": "有 agent 在等你",
	"tray.unread":  "有新动静",

	"tab.sessions": "会话",
	"tab.chat":     "聊天",
	"tab.settings": "设置",

	"new.title":     "新会话",
	"new.source":    "在",
	"new.cwd":       "目录",
	"new.cwdHint":   "agent 在哪个目录里跑；留空用它的默认值",
	"new.first":     "第一句话",
	"new.firstHint": "可选：直接开始提问",
	"new.start":     "开始",
	"new.none":      "没有能新建会话的连接。",

	"palette.title":     "全局搜索",
	"palette.placeholder": "搜索会话和正文…",
	"palette.searching": "搜索中…",
	"palette.none":      "没有匹配。",
	"palette.hint":      "输入即可搜索所有来源的所有会话。",
	"palette.failed":    "部分来源搜索失败",
	"palette.openSession": "打开这个会话",

	"terminal.title":  "本地辅助 shell · 非 agent 终端",
	"terminal.close":  "关闭终端",
	"terminal.failed": "本地辅助 shell 没能启动",
	"terminal.hint":   "roost 在运行时加载 Ghostty 的终端模拟器，首次启动会下载一次。防火墙挡住这个下载是最常见的原因。",
}
