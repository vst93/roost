# roost 重写计划（Asuka → MyGo）

> 2026-11-22 · 状态：**待用户确认后开工**。目标：把当前 Asuka 版（`app/*.asuka`，18k 行，只读 Linux 会话列表）整体废弃，
> 用 [egoist/mygo](https://github.com/egoist/mygo) 的**原生 UI** 从零重写一个 Alma 形态、Codex 观感的 agent 客户端。
> 产品边界不变：roost 只观察与遥控**用户自己运行的** Hermes / herdr，不托管、不拉起任何 agent（沿用 `docs/PRINCIPLES.md` D0）。

---

## 0. 本机已核验的事实（不是推测）

| 项 | 结果 |
|---|---|
| Go | 本机 `go1.26.3`；mygo v0.10.0 要求 `go >= 1.27.3` |
| 工具链 | `GOPROXY=https://goproxy.cn GOTOOLCHAIN=auto GOSUMDB=sum.golang.google.cn` 可自动拉到 go1.27.4，**可用**；直连 `golang.org/toolchain` 超时，必须走镜像 |
| 依赖 | `github.com/egoist/mygo v0.10.0` 已进模块缓存；`go.mod` 只需 `mygo` + `purego` + `x/net` + `x/text` |
| 构建 | `examples/counter-native` 用 mygo v0.10.0 编译通过，产物 14.8 MB |
| 运行 | 该二进制在本机 Xvfb 下成功起窗（GTK4 4.22 + libadwaita 1.9 + WebKitGTK 6.0 均在） |
| 关键能力 | `ui/markdown`（流式 + 复制按钮 + 数学/表格）、`plugins/terminal`（Ghostty libghostty-vt）、`plugins/glass`、`plugins/automation`（外部 E2E）、`plugins/updater`、`mygo.Secrets`（Keychain/Secret Service/凭据管理器）、`ui.Sidebar/List/Split/TextArea/Collapsible/Tabs/FindBar/Autocomplete/Tooltip/Popover/AlertDialog/ContextMenu`、`ui.Router`、i18n 目录、`mygo.Notifications`、移动端 iOS/Android + `mygo build -platform` |
| 旧代码量 | `app/*.asuka` 18,294 行；`internal/**/*.go` 42,940 行；`docs/*.md` 340 个文件 |

结论：**mygo 路线的硬阻塞为零**。唯一需要固化的是 Go 工具链与模块镜像（写进 `docs/BUILD.md` 与 CI）。

---

## 1. 路线选择（需拍板项，附推荐）

### 1.1 UI 用 mygo 原生 UI，不用 webview

| | 原生 UI（`ui` 包） | Web 前端（WebView + TS IPC） |
|---|---|---|
| 观感 | 自绘 GPU，Codex 那种密度与克制可直接落地 | CSS 更自由，但和系统控件/菜单/托盘割裂 |
| 依赖 | 纯 Go，无前端构建链 | 需要 Bun/Vite/TS 与生成式客户端 |
| 现成件 | markdown 流式渲染、终端、玻璃、FindBar、Sidebar、List 虚拟化 | 需自己找 markdown/终端方案 |
| 移动端 | 同一套 view 跑 iOS/Android | 同样可行，但两套样式维护 |
| 体积/启动 | 单二进制、秒开 | 多一个 webview 进程与前端资源 |

**推荐：原生 UI。** 只有"以后要做富文档编辑/网页嵌入"时才考虑局部 webview（mygo 支持同窗口混用）。

### 1.2 旧代码怎么处理

**推荐：**
1. `main` 打标签 `legacy/asuka-0.2.12` 并保留分支 `legacy/asuka`（远端 push 一份，不删）。
2. `docs/` 里 340 个里程碑文档移入 `docs/legacy/`，**只保留** `PRINCIPLES.md`（D0 无感原则）、`HERMES-API.md`（协议事实）、`POSITIONING.md`（产品定位）三份作为输入，其余作历史归档。
3. `internal/**`、`app/**`、`scripts/**` 清空重写。**唯一例外**：Hermes 协议细节（REST 路径、WS 方法名、PKCE 四步、ws-ticket）从 `docs/HERMES-API.md` 与旧 `internal/hermes/` 取事实，**代码重写**，不复制旧实现。

### 1.3 目标平台节奏

桌面（macOS / Windows / Linux）先做全，移动端（iOS / Android）在 R9 接入，且**移动端只做 hub 客户端**（连不上本机 unix socket，也不 fork 进程）。

---

## 2. 目标架构

```
cmd/roost          GUI 应用（mygo 原生 UI，单二进制）
cmd/roostd         可选 hub（用户显式启动；不托管 agent）
        │
internal/app       mygo 窗口 / 屏幕 / 组件（唯一 import mygo 的层）
internal/view      纯展示逻辑：分组、状态色、格式化、i18n 键（零依赖，可单测）
        │
internal/client    统一客户端接口：直连适配器 或 hub（同一契约）
        │
internal/adapter   Adapter 契约 + 能力位
  ├── hermes/      REST + JSON-RPC WS（send / approve / clarify / interrupt / events）
  ├── herdrtui/    已运行 TUI 的 socket：list / read / prompt / send-keys
  ├── herdrcore/   OpenRPC（hc serve）：list / read / terminal.send / interrupt / push
  ├── codex/       只读历史（rollout jsonl）
  └── claude/      只读历史（transcripts jsonl）
        │
internal/core      领域模型：Session / Event / Cap / Approval / Source（无 IO、无 UI）
internal/store     设置（JSON）、凭据（mygo.Secrets）、每来源 UI 状态（草稿/队列/阅读位置）
internal/hub       HTTP/SSE：给远端与移动端复用适配器
```

硬规则（写进 CI 检查）：
- `internal/core`、`internal/view` 不得 import `mygo`、`net`、`os`。
- 生产源码不得出现启动 agent 二进制的调用（D0 结构性判据）。
- `internal/adapter/*` 的写操作必须由能力位控制；只读连接不渲染发送/新建入口。

### 2.1 连接与来源模型

一个 **Source** = 一个用户配置的连接（`kind` + `base_url`/`socket` + 认证 + 可选远端）。同 id 会话跨来源必须完全隔离（旧版踩过的坑：草稿/队列/阅读位置串标）。UI 上任何"回到会话"的动作只导航、不发送。

### 2.2 能力位（决定 UI 形状，不猜）

`list / read / watch / send / interrupt / approve / clarify / keys / terminal / search / new / resume / expand`

连接建立后先取能力位，再决定 composer、New session、Stop、审批卡片的可见性；不可用就显式说明"该连接只读 / 缺少 X"，禁止静默降级到别的通道。

---

## 3. 界面：Alma 的组织 + Codex 的皮肤

### 3.1 布局（桌面）

```
┌────────────┬──────────────────────────────────────┬─────────────┐
│ sidebar    │ header: 标题 · 来源 · 状态 · ⋯        │ inspector   │
│ 280        ├──────────────────────────────────────┤ 可选 320    │
│            │                                      │             │
│ Needs you  │  transcript（max-width 760 居中）     │ 审批 /      │
│  ● 2       │  user 气泡右对齐，agent 左对齐 Markdown│ clarify /   │
│ Working    │  工具调用一行折叠，展开是等宽块 + 复制 │ 终端 pane   │
│  ● 1       │                                      │             │
│ Done       │                                      │             │
│            ├──────────────────────────────────────┤             │
│ 会话行 52px │ composer（圆角 18，内嵌 chips + 圆形发送）│           │
└────────────┴──────────────────────────────────────┴─────────────┘
```

- 侧栏 = `ui.Sidebar` 三段：**Needs you / Working / Done**（Alma 的心智），段内按来源分组；行右侧 6px 状态点。
- 标题栏：`TitleBarStyle: TitleBarHidden` + `c.TitleBar()` 内缩，红绿灯压在侧栏上方，整条 `DragWindow()`。
- 窄窗（<900）：侧栏折叠为可切换全屏列表；inspector 变底部抽屉。
- 移动端：底部 tab（Sessions / Chat / Settings），`ui/mobile` 的系统导航。

### 3.2 设计 token（沿用并收敛旧 `docs/DESIGN.md`）

| token | dark | light | 用途 |
|---|---|---|---|
| bg | `#0B0B0C` | `#FFFFFF` | 窗口底 |
| panel | `#111113` | `#FAFAFA` | 侧栏 |
| elevated | `#17171A` | `#F2F2F2` | composer / 代码块 |
| hover | `#1C1C20` | `#EFEFEF` | 行 hover |
| selected | `#232327` | `#E8E8E8` | 选中行 |
| hairline | `#26262B` | `#E6E6E6` | 1px 分隔 |
| text / text2 / text3 | `#EDEDEF` / `#A0A0A8` / `#8C8C94` | `#111` / `#5C5C63` / `#66666E` | 正文 / 次级 / 三级 |
| working | `#D9A441` | `#8F5C00` | 干活中 |
| blocked | `#E06C75` | `#B22C1F` | 等你 |
| done | `#6BAF7B` | `#276B43` | 完成 |
| unknown | `#6C6C74` | `#84848B` | 未知 |

圆角 18/12/8/999；间距 4/8/12/16/24/32；正文 15/1.6，UI 13，元信息 11，等宽 12.5。
主题经 `c.SetTheme()` + `WithPreferences(c.Preferences())` 跟随系统；液态玻璃用 `plugins/glass`，且必须保证对比度（沿用旧版 ≥4.5:1 的实测地板）。

### 3.3 键盘（Codex 手感）

`⌘K` 命令面板（跳会话 / 切来源 / 新建）· `⌘1..9` 切会话 · `⌘Enter` 发送 · `Esc` 停止在途 turn / 关面板 · `⌘F` 正文查找（`ui.FindBar`）· `j/k` 列表移动 · `⌘,` 设置 · `⌘R` 刷新。

---

## 4. 里程碑（每轮都有可验收产物）

| # | 名称 | 交付 | 验收 |
|---|---|---|---|
| **R0** | 备份与地基 | `legacy/asuka` 标签+分支；清空 `app/` `internal/` `scripts/`；新骨架 `cmd/roost` 起一个空窗口；`docs/BUILD.md` 固化 go1.27.3 + 镜像；CI：linux/windows/darwin 的 build+vet+test | 三平台 `go build ./...` 通过；空窗口在本机 Xvfb 起来；CI 绿 |
| **R1** | 领域 + 假适配器 + 三段侧栏 | `internal/core`、`internal/adapter` 契约、`internal/view` 纯逻辑、`internal/app` 三栏壳；假适配器喂 20 条会话（含 blocked/working/done/unknown） | `ui.NewTester` 单测：分组正确、状态点颜色、窄窗折叠；截图与设计稿一致 |
| **R2** | Hermes 直连端到端 | REST 列表/正文 + WS 事件订阅 + 发送 + 审批/clarify/中断；Markdown 流式（`markdown.Stream`→`View`）；工具调用折叠 + 复制；凭据进 `mygo.Secrets` | 对真实 `hermes serve` 跑通：列表→正文→发一句→收到流式回复→审批一次→Stop；离线/401/503 显式报错且不自动换通道 |
| **R3** | 多来源 + 设置 + 中英 | 连接增删改、测试连接、能力位展示、每来源隔离的草稿/队列/阅读位置、i18n（zh-Hans/en）、主题切换、`preferences` 持久化 | 同 id 两来源互不串标；只读来源无 composer；杀掉服务后 UI 显式提示；设置崩溃/损坏保护 |
| **R4** | herdr TUI + 终端视图 | TUI socket 适配（list / read / prompt / send-keys）；"回到真实终端" = `plugins/terminal` 打开本地 shell 或按 pane 读屏镜像；显式选 pane + workspace 校验 | 在真 `herdr` 上：列表、读屏、发一句、切回终端；不自动选 pane；不抢焦点 |
| **R5** | herdr-core | OpenRPC 适配：list / read / `terminal.send` / interrupt / push 事件；双通道在 UI 上可区分（tui / core 徽标） | 对真 `hc serve` 跑通全链路；两个 runtime 同时挂载不串数据 |
| **R6** | 桌面系统集成 | 通知（`mygo.Notifications`，needs-you 才弹）、托盘/菜单栏未读数、全局快捷键唤起、深链 `roost://`、单实例锁、最近文档式"最近会话" | blocked 事件 3s 内出通知；点通知跳到对应会话；关窗不留后台进程 |
| **R7** | 远端 hub + 配对 | `cmd/roostd serve`：token/配对码、SSE 事件、CORS；客户端可连远端（Bearer / basic+PKCE 复用 Hermes 那套）；多机来源并列 | 本机起 hub，另一台机器（或移动端）连上，列表/正文/发送/审批全通；hub 只能显式启动 |
| **R8** | 打包与分发 | `mygo build`：macOS `.app`+`.dmg`（签名/公证）、Windows `.exe`+安装器、Linux tar+deb/rpm/AppImage；`plugins/updater` 签名更新；CI 出产物 | 三平台安装包能装能跑；升级路径可用；产物校验脚本通过 |
| **R9** | 移动端 | iOS/Android 用同一 `internal/app` 的移动布局（`ui/mobile`）；hub-only；推送（APNs/FCM 或 `plugins/push`） | 模拟器/真机跑通列表→正文→回复→审批；后台推送到达 |

R0–R3 是"可用"门槛（Hermes 全链路 + 像样的 UI），R4–R5 补齐 herdr 双接，R6–R8 是"能发版"，R9 是"六端齐"。

---

## 5. 测试与验收

1. **纯逻辑单测**：`internal/view`、`internal/core`（分组、状态映射、能力位、来源隔离、i18n 文案）——无窗口、无网络。
2. **视图单测**：`ui.NewTester` 驱动 `internal/app` 的每个屏幕（点击、输入、滚动、快捷键），断言文本与状态。
3. **适配器契约测试**：一套 `adaptertest` 套件，假服务（httptest + fake ws）跑全部适配器；真机验收脚本单独放 `scripts/smoke/`。
4. **E2E**：`plugins/automation`（`-tags e2e`）+ `mygo-automation` CLI 驱动真窗口，截图 + 元素断言；Xvfb 下可跑，macOS 本机跑一次。
5. **截图基线**：三主题（dark/light/高对比）× 中英，关键屏 5 张，作为视觉回归基线。
6. **D0 检查**：`go vet` 自定义 analyzer 或 grep 断言——源码无 agent 二进制启动、无 DB 读取、无代理注入。

---

## 6. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| mygo 仍在 0.x（v0.10.0），API 会变 | 编译中断 | 版本 pin 到精确 tag；`internal/app` 是唯一接触 mygo 的层，升级只改一处；CI 固定 go1.27.3 |
| 需要 go1.27.3，本机 1.26.3 | 无法构建 | `GOTOOLCHAIN=auto` + goproxy.cn 已验证可用；写进 `docs/BUILD.md` 与 CI env |
| `plugins/terminal` 首次要下 libghostty-vt | 首启慢/离线失败 | 构建期预取并打进包；失败时降级为"只读屏幕镜像 + 提示" |
| Hermes 远端鉴权（PKCE / ws-ticket）复杂 | 登录失败难排查 | 复用旧文档已实测的四步流程；错误原文直接呈现；凭据只进系统钥匙串 |
| herdr 双运行时状态不互通 | 用户困惑 | UI 明示 runtime 徽标；不同 runtime 的来源分开列，不合并 |
| 移动端连不上本地 socket | 功能缺口 | 移动端只走 hub；文案明确"需要桌面端 hub" |
| 重写期间旧功能回退 | 用户丢功能 | `legacy/asuka` 分支保留可运行版本；R2 完成前不发版 |

---

## 7. 需要你拍板的 5 件事

1. **UI 路线**：原生 UI（推荐）还是 webview 前端？
2. **旧代码**：按 §1.2 归档到 `legacy/asuka` 后清空（推荐），还是保留 `internal/hermes` 等适配器做增量重写？
3. **herdr"回到真实终端"**：只做 pane 读屏镜像 + `send-keys`（Alma 的 A 方案，推荐），还是要本地真 pty 终端？
4. **hub（`roostd serve`）**：保留（远端/移动端必需，推荐），还是这轮只做桌面直连？
5. **节奏**：先 R0–R3 打通 Hermes + 好看的三栏（约 4 个里程碑后可见成品），还是先 R1 只做 UI 壳给你看观感？

确认后我从 R0 开始：备份分支 → 清空 → 骨架窗口跑起来 → 再逐轮推进。
