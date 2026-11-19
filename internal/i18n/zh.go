package i18n

// The Chinese catalog (UI contract §2.5). One line per key in keys.go.
//
// Two rules the tests enforce:
//
//   - every key in keys.go has a line here (TestCatalogsAgree). A missing line
//     falls back to English at run time, which is right for a user and wrong for
//     a build: a half-translated screen is the failure this table exists to
//     prevent.
//   - every format verb survives translation (TestCatalogVerbsAgree): a `%d`
//     dropped in Chinese prints "%!d(MISSING)" on a real screen.
//
// The words are 简体中文, and the punctuation is the full-width kind a Chinese
// sentence uses (，。：；「」) rather than ASCII — a mixed line reads as machine
// output. Product names (roost, Hermes, herdr, roostd), commands (`hermes
// serve`, --port), environment variables and paths stay as they are: they are
// what a person types, not words to translate.
//
// "Agent" stays English on purpose: roost's own sidebar heading is the hub's
// word for what it serves, and 智能体 is not what a person running these tools
// says. The same goes for Token, Hub and Dashboard.
var catalogZH = map[Key]string{
	// ── the window's chrome and the composer ───────────────────────────────
	KeyRefresh:         "刷新",
	KeyNewSession:      "新建会话",
	KeySend:            "发送",
	KeyCancel:          "取消",
	KeyComposerHolder:  "给 agent 发消息…",
	KeySending:         "发送中…",
	KeyCancelled:       "已取消。",
	KeySendOff:         "这个通道不能发送消息。",
	KeyStop:            "停止",
	KeyInterruptOff:    "这个通道不能停止一轮对话。",
	KeySettings:        "设置",
	KeyDone:            "完成",
	KeySave:            "保存",
	KeyTestConnection:  "测试连接",
	KeyTesting:         "测试中…",
	KeyOpenSettings:    "打开设置",
	KeyRetry:           "重试",
	KeyCopy:            "复制",
	KeySessions:        "会话",
	KeyFullOutput:      "完整输出",
	KeyLoading:         "加载中…",
	KeySearching:       "搜索中…",
	KeySidebarToggle:   "会话",
	KeyCancelTurnLabel: "取消",

	// ── the sidebar ────────────────────────────────────────────────────────
	KeyAgent:        "Agent",
	KeyAgentDefault: "默认",
	KeyAgentDead:    "（不可用）",
	KeyGroupBlocked: "需要你",
	KeyGroupWorking: "进行中",
	KeyGroupDone:    "已完成",
	KeyGroupIdle:    "空闲",

	// ── the transcript ─────────────────────────────────────────────────────
	KeyPickText:        "选一个会话",
	KeyPickHint:        "从左边选一个。",
	KeyPickHintNarrow:  "点「会话」选一个。",
	KeyNewTitle:        "在 ~ 下新建会话",
	KeyExternalChip:    "外部会话",
	KeyExternalConfirm: "外部会话 —— 再按一次「发送」确认。",
	KeyUntitled:        "（无标题）",
	KeyAuthorYou:       "你",
	KeyAuthorAssistant: "助手",
	KeyAuthorThinking:  "思考",
	KeyCodeHeading:     "输出 · %s 字符",
	KeyJustNow:         "刚刚",
	KeyMinutesAgo:      "%d 分钟前",
	KeyHoursAgo:        "%d 小时前",
	KeyDaysAgo:         "%d 天前",
	KeyNoTime:          "—",
	KeyMsgOne:          "1 条消息",
	KeyMsgMany:         "%d 条消息",
	KeySessionOne:      "1 个会话",
	KeySessionMany:     "%d 个会话",
	KeyToolCall:        "工具调用",
	KeyToolResult:      "工具结果",
	KeyToolGeneric:     "工具",

	// ── the status words (D2's five states) ────────────────────────────────
	KeyStatusBlocked: "等你处理",
	KeyStatusWorking: "进行中",
	KeyStatusDone:    "已完成",
	KeyStatusIdle:    "空闲",
	KeyStatusUnknown: "未知",

	// ── search ─────────────────────────────────────────────────────────────
	KeySearchPlaceholder: "在 agent 的索引里搜索…",
	KeySearchClear:       "清除搜索",
	KeySearchOff:         "这个通道没有搜索索引。",
	KeySearchNoHits:      "没有匹配。",

	// ── the approvals panel ────────────────────────────────────────────────
	KeyApprovalsTitle:       "在等你",
	KeyApprovalCannotAnswer: "roost 回答不了这一条 —— 请打开 agent 自己的窗口。",
	KeyApprovalValueHolder:  "值",
	KeyApprovalReply:        "回复",
	KeyApprovalAnswerFailed: "回答没有送到",
	KeyApprovalRefresh:      "重新读取",
	KeyClarifyPlaceholder:   "你的回答",
	KeyApprovalSend:         "回答",
	KeyApprovalsMore:        "还有 %d 条在等",

	// ── the connect guidance ───────────────────────────────────────────────
	KeyConnectHermesTitle:        "连接 Hermes",
	KeyConnectHermesLine:         "roost 通过 Hermes 的服务端读取，从不读它的数据库。",
	KeyConnectHermesUnauthorized: "服务在，但不接受这个 token。",
	KeyConnectHubTitle:           "连接 hub",
	KeyConnectHubLine:            "roost 通过 hub 读取会话，从不读 agent 的数据库。",
	KeyConnectHubUnauthorized: "hub 在，但不接受这个 token。如果刚轮换过，粘贴新的那个 —— " +
		"它在跑 hub 那台机器的 ~/.config/roost/token。",
	KeyRepairTitle:     "agent 的服务没在跑",
	KeyHubNeededText:   "先设置一个 hub",
	KeyHubNeededHint:   "把 roost 指向你的 hub，然后保存。",
	KeyUseHubToken:     "用 hub 的 token",
	KeyHubTokenCaption: "读自 %s",
	KeyHubTokenSameNote: "那个文件里就是 hub 刚拒掉的 token，说明 hub 跑的是另一个 —— " +
		"$ROOST_TOKEN、--token 或 --token-file。",
	KeyRepairAgentDown: "hub 背后的 agent 服务没在跑",
	KeyChannelOffline:  "（离线）",
	KeyChannelToken:    "（token）",
	KeyChannelNoPush:   "（无推送）",

	// ── the settings panel ─────────────────────────────────────────────────
	KeyGroupConnection: "连接",
	KeyGroupAppearance: "外观",
	KeyGroupLanguage:   "语言",
	KeyGroupAbout:      "关于",

	KeyHermesHeading:      "Hermes",
	KeyHermesSectionName:  "Hermes 设置",
	KeyHermesURLLabel:     "Hermes 地址",
	KeyHermesTokenLabel:   "会话 token",
	KeyHermesAuthLabel:    "认证方式",
	KeyHermesUserLabel:    "用户名",
	KeyHermesPassLabel:    "密码",
	KeyAuthTokenSegment:   "Token",
	KeyAuthPasswordSegmnt: "账号 + 密码",
	KeyHermesAuthNote: "Token：实例启动时给的那个值（HERMES_DASHBOARD_SESSION_TOKEN=…），" +
		"本机和远端 dashboard 都能用。账号 + 密码：dashboard.basic_auth 的凭据；" +
		"roost 替你登录，并保存拿到的会话 token。",
	KeyHermesAuthIncompl: "账号 + 密码需要用户名和密码都填。",

	KeyHubHeading:     "Hub",
	KeyHubSectionName: "Hub 设置",
	KeyHubURLLabel:    "Hub 地址",
	KeyHubTokenLabel:  "Token",

	KeyAppearanceSectionName: "外观设置",
	KeyThemeBlackSegment:     "黑",
	KeyThemeWhiteSegment:     "白",
	KeyThemeGraySegment:      "灰",
	KeyAppearanceNote:        "黑、白、灰：整个窗口立刻变，选择保存在 roost 的设置文件里。",
	KeyAppearanceNoteWeb:     "黑、白、灰：整个窗口立刻变，选择保存在这个浏览器里。",

	KeyLanguageSectionName: "语言设置",
	KeyLanguageLabel:       "语言",
	KeyLanguageNote:        "这个窗口里的每个字立刻变，选择保存在 roost 的设置文件里。",
	KeyLanguageNoteWeb:     "这个窗口里的每个字立刻变，选择保存在这个浏览器里。",

	KeyAboutSectionName: "关于 roost",
	KeyAboutIntro:       "roost 通过各个 agent 自己的接口读取，从不写它们的配置、数据库或终端。",
	KeyAboutStoreLabel:  "设置文件",
	KeyAboutChannelLbl:  "当前通道",
	KeyAboutWebStore:    "这个浏览器的存储（网页没有文件）",
	KeyAboutNoChannel:   "还没有",
	KeySavedHermes:      "已保存。这个窗口现在读这个 Hermes 服务。",
	KeySavedHub:         "已保存。这个窗口现在读这个 hub。",

	// ── the settings panel's per-field lines (§2.6) ────────────────────────
	KeyHelpHermesURL: "`hermes serve` 正在监听的地址。端口不用改，" +
		"除非你启动时用了 --port。",
	KeyHelpHermesToken: "服务启动时给的部署密钥（HERMES_DASHBOARD_SESSION_TOKEN=…）。" +
		"粘贴进去就能连上。",
	KeyHelpHermesAccount: "dashboard.basic_auth 的凭据。roost 替你登录，" +
		"并保存拿到的会话 token。",
	KeyHelpHubURL: "`roostd serve` 正在监听的地址，跑在哪台机器就填哪台。" +
		"局域网地址也可以。",
	KeyHelpHubToken: "hub 的 bearer token：在跑 hub 那台机器上、" +
		"roost 设置文件旁边的 `token` 文件。`roostd token rotate` 会重写它。",

	// ── Test connection's answers ──────────────────────────────────────────
	KeyProbeOK:            "ok · %s · %d 个会话",
	KeyProbeLoggedIn:      "（用账号登录了，%d 次）",
	KeyProbeCredAccount:   "账号 + 密码（Bearer）",
	KeyProbeCredNone:      "没有凭据",
	KeyProbeCredLocal:     "会话 token（本地 header）",
	KeyProbeCredBearer:    "会话 token（Bearer）",
	KeyProbeHermesNoSvc:   "%s 上没有服务在监听",
	KeyProbeHermesRefused: "%s 上的服务不接受这个 token",
	KeyProbeHubRefused:    "%s 上的 hub 不接受这个 token",
	KeyProbeHubThisToken:  " —— 这就是它写的那个 token",
	KeyProbeHubPasteToken: " —— 粘贴它写的那个（roostd token rotate 会重写它）",
	KeyProbeHubAgentDown:  "%s 上的 hub 在，但它背后的 agent 没在跑",
	KeyProbeHubNoAgent:    "%s 上的 hub 连不上它的 agent：%s",
	KeyProbeHubAnswered:   "%s 上的 hub 回了 %s",
	KeyProbeHubTimeout:    "%s 上的 hub 没有及时应答",
	KeyProbeHubNoService:  "%s 上没有 hub 在监听",

	// ── the settings document's own failures ───────────────────────────────
	KeyHubIncomplete:     "hub：URL 和 token 都要填",
	KeyBrowserNoStore:    "这个浏览器不允许 localStorage",
	KeyNoConfigDirectory: "设置：没有可写的配置目录",
}
