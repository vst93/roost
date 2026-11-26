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
	// Sections
	"bucket.needsYou": "Needs you",
	"bucket.working":  "Working",
	"bucket.done":     "Done",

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
	"event.thinking": "Thinking",
	"event.error":    "Error",
	"event.notice":   "Notice",
	"event.expand":   "Show more",
	"event.collapse": "Show less",
	"event.copy":     "Copy",

	// Composer
	"composer.placeholder": "Reply to the agent…",
	"composer.readonly":    "This connection is read-only",
	"composer.answerFirst": "Answer what is waiting first",
	"composer.send":        "Send",
	"composer.stop":        "Stop",
	"composer.hint":        "Enter to send · Shift+Enter for a new line",

	// Asks
	"ask.title":     "Waiting on you",
	"ask.approval":  "Approval needed",
	"ask.clarify":   "Question",
	"ask.secret":    "Input needed",
	"ask.answer":    "Answer",
	"ask.cancel":    "Dismiss",
	"ask.secretHint": "This is not echoed back into the transcript.",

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
	"action.terminal": "Open terminal",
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
	"settings.noSources":   "No sources yet. Add your Hermes or herdr to begin.",
	"settings.caps":        "This connection can",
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

	// Search
	"search.placeholder": "Search this transcript",
	"search.none":        "No matches",
	"search.count":       "%d of %d",
	"search.all":         "All sources",
	"search.noResults":   "Nothing matched.",
}

var zh = map[string]string{
	"bucket.needsYou": "等你处理",
	"bucket.working":  "进行中",
	"bucket.done":     "已完成",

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
	"event.thinking": "思考",
	"event.error":    "错误",
	"event.notice":   "提示",
	"event.expand":   "展开",
	"event.collapse": "收起",
	"event.copy":     "复制",

	"composer.placeholder": "回复 agent…",
	"composer.readonly":    "这个连接是只读的",
	"composer.answerFirst": "先回答等你处理的问题",
	"composer.send":        "发送",
	"composer.stop":        "停止",
	"composer.hint":        "Enter 发送 · Shift+Enter 换行",

	"ask.title":      "等你处理",
	"ask.approval":   "需要批准",
	"ask.clarify":    "需要回答",
	"ask.secret":     "需要输入",
	"ask.answer":     "回答",
	"ask.cancel":     "先不管",
	"ask.secretHint": "这段内容不会写回会话记录。",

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
	"action.terminal": "打开终端",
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
	"settings.noSources":   "还没有来源。添加你的 Hermes 或 herdr 就能开始。",
	"settings.caps":        "这个连接可以",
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

	"search.placeholder": "在正文里搜索",
	"search.none":        "没有匹配",
	"search.count":       "第 %d / %d",
	"search.all":         "所有来源",
	"search.noResults":   "没有匹配的内容。",
}
