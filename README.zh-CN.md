# roost

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**把正在跑的 coding agent，收进一个安静的窗口。**

roost 把 Hermes、herdr，以及本地保存的 Codex / Claude Code / Pi 对话汇到一个顺眼的工作区：
谁在等你一眼就能看到，对话像聊天一样读，审批和回复顺手完成，需要时一键回到真实终端。

[English](README.md) · [中文](README.zh-CN.md) · [构建与打包](docs/BUILD.md) · [技术说明](docs/TECHNICAL.md)

</div>

<p align="center">
  <img src="docs/screenshots/desktop-chat-zh.png" alt="roost 桌面端：像聊天一样阅读 agent 对话，直接审批" width="860">
</p>

## 功能一览

- **先看该你处理的。** 会话按「等你处理 / 进行中 / 最近」排好，提醒角标一眼可见，`Cmd/Ctrl+Shift+J` 直接跳到下一条等你的会话。
- **对话像聊天一样好读。** 消息、思考、工具调用和流式回复按顺序排版，不再是满屏终端输出。
- **不用切窗口就能回复和审批。** 审批和澄清请求变成对话里的按钮，点一下就行；也可以直接回复、停止工作。
- **随时回到真实终端。** 任意 herdr 窗格都能在对话和真实终端之间切换，键盘、鼠标、回滚和全屏程序照常可用。
- **本地历史集中在一处。** 「历史记录」汇总 Pi、Codex、Claude Code 保存的会话，只读浏览，一键交给正在运行的 herdr 继续。
- **本地、远端、手机都行。** 连本机的服务，连另一台机器，或者用手机随时看进度、审批和回复。

<p align="center">
  <img src="docs/screenshots/desktop-terminal-zh.png" alt="roost 桌面端：一键切回真实终端" width="860">
</p>

## 手机端

手机版（Android）是远程客户端：它不跑 agent，只连回你电脑或服务器上的 Hermes 服务或 `roostd` 中继。
在手机上刷一眼谁在等你、点按钮审批、回复一句，然后在电脑前接着干。

<p align="center">
  <img src="docs/screenshots/mobile-sessions-zh.png" alt="手机端会话列表" width="240">
  &nbsp;&nbsp;
  <img src="docs/screenshots/mobile-chat-zh.png" alt="手机端对话" width="240">
</p>

## 安装

**macOS / Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash
```

**Windows（PowerShell）**

```powershell
irm https://raw.githubusercontent.com/vst93/roost/main/scripts/install.ps1 | iex
```

脚本会识别系统和架构，下载最新稳定版并校验 SHA-256 后安装。需要预览版或指定版本：

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --pre-release
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --version 0.3.15
```

国内网络慢时脚本会自动切换镜像；也可以加 `--skip-github` 只用镜像，或用 `--lang zh` 让提示显示中文。
**Android：** 到 [Releases](https://github.com/vst93/roost/releases) 下载 APK。

## 开始使用

1. **连接来源。** 打开「设置 → 来源」，添加正在运行的 Hermes 服务，或开启发现到的 herdr 连接（保存前可以先点「测试连接」）。刚装好还没配置也没关系：roost 会用示例数据带你看看界面。
2. **选一个会话。** 从侧栏挑一个对话，像读聊天一样看它做到哪了。
3. **回复、审批，或切到终端。** 需要拍板时直接点按钮；想看原始终端就切到「终端」，操作完再切回来。

### 接入 herdr

roost 的主要工作流围绕 **herdr**：herdr 管理终端窗格和里面的 coding agent，roost 读取对话、发送回复，
并随时切回真实终端。roost 不会安装、启动或改动 herdr，只连接你自己运行的那一个。

```sh
curl -fsSL https://herdr.dev/install.sh | sh   # macOS / Linux，或 brew install herdr
herdr
```

Windows 可用 `irm https://herdr.dev/install.ps1 | iex` 安装。装好后在项目目录运行 `herdr`，在窗格里启动 agent，
再到「设置 → 来源 → 本地服务」开启连接即可。首次打开 roost 会有分步引导，菜单里也能重新打开。

### 可以连接什么

| 来源 | 可以做什么 |
|---|---|
| **Hermes** | 阅读、回复、审批与澄清、停止工作——走官方接口和事件流 |
| **herdr TUI** | 读取 Agent 对话，在选中的窗格里回复、停止、打开终端 |
| **herdr-core** | 在能力允许时读取并控制终端会话 |
| **ACP** | 使用已配置的本地 ACP 适配器的能力 |
| **Codex / Claude Code / Pi 历史** | 只读浏览已保存的对话，可在本地 herdr 中继续 |

界面只显示来源真实支持的操作：只读历史没有回复框，不支持审批的来源不显示审批按钮。

## 远程访问：`roostd`

想让手机或另一台电脑连到常开的机器时，在那边装无界面中继 `roostd`——一个静态二进制，
不需要桌面、显示环境或 GTK：

```sh
curl -fsSL https://raw.githubusercontent.com/vst93/roost/main/scripts/install.sh | bash -s -- --server
```

然后注册成后台服务并生成连接 token：

```sh
roostd service install -gen-token   # 写入配置、开机自启并立即启动
roostd service status               # 管理器、是否安装、自启、运行中
roostd update                       # 升级服务端并重启（默认正式版）
roostd update -pre-release          # 升级到最新预览版
```

客户端在「设置 → 来源 → 远端来源」里填地址和 token 就能连。完整参数、TLS 和配置说明见 [构建与打包](docs/BUILD.md)。

## 任务

把一条需求变成工单，交给 agent 自己去做。Tasks 是跑在 `roostd` 机器上的一个小队列；
桌面应用内置了同一套服务，所以不装 `roostd` 也能直接用（内置中继开启时，配对的手机也能用；手机端本身不调度）。

```sh
roostd -tasks                       # 显式开启；数据放在配置目录下的 roost/tasks
roostd tasks spaces create -name my-repo -base-dir /srv/my-repo -agent codex -branch main
roostd tasks create -space <space> -title "修一下上传测试的偶发失败"
roostd tasks start <task>
roostd tasks events -task <task>     # 每一次状态变化，按顺序
```

每张工单在 roost 自己管理的 `roost/task-<id>` 分支和独立工作树里执行。agent 空闲后 roost 提交工作树，
在集成工作树里把它合并进目标分支并跑空间的 `verify` 钩子，通过才快进目标分支；否则停在 **blocked**，
成果留着给你看。开了 `manual_accept` 的工单会停在 **review**，`approve` 时交付你审过的那一个候选提交。

- 一个环境 = 一台提供任务服务的机器。桌面端「本机」天然就是一个环境：应用内嵌了服务，数据放在设置目录旁的 `tasks/`
  目录里；其它机器是跑了 `roostd -tasks` 的实例，把地址加成 Roost 中继连接，或者用 SSH 连接也行（客户端会读远端
  `~/.config/roost/roostd.json` 并经 SSH 隧道探测 `GET /v1/capabilities`，只有回答 `tasks.enabled` 的连接才算环境）。
  不同环境之间不合并、不跨环境调度。
- 本机或任一连接提供任务服务时，任务入口（桌面侧栏 / 手机顶栏）就会出现；不想看可以在 **设置 → 通用 → 任务** 里关掉。
  任务是一个独立页面：左边空间，右边工单，带状态筛选和搜索框。
- 空间记录仓库、目标分支、Bot（可选已保存的 Bot，或只给这个空间配置工具/模型/附加参数）、**工作空间指令**（以纯文本放在每个任务 prompt 最前面，兼容 pi、codex、claude 等各类工具）、并发上限、分支交付开关，以及可选的 `setup` / `verify` / `cleanup` 钩子。
  分支交付拆成四个独立勾选：**自动 Commit** 提交任务分支的改动，**自动验收** 让验证通过的任务跳过待验收，**自动合并** 在验收通过后把功能分支合并进目标分支，**合并后 Push** 在目标分支合并完成后推送目标分支；功能分支不会自动推到远端。
  空间在任务页里直接新建、编辑、删除（空间 → 新建 / 编辑 / 删除），桌面端表单是一张浮在任务窗口上的卡片：先挑目录（可用浏览选择器或粘贴路径），空间名默认取目录名、自动读取分支和模型目录供点选（分支、Bot、模型都是可输入下拉）；表单按「仓库 / Bot / 工作空间指令 / 执行与交付」分组，宽屏两列排布、窄屏单列；执行区的四个分支开关排成紧凑的两行两列；钩子、自动调度、自动重试和超时收在默认折叠的「高级设置」里（已有空间用到这些设置时自动展开）；`delivery`（`auto` / `manual` / `none`）仍保留在 API、CLI 和工单级覆盖中；CLI 走同一套 API。
- 工单可以在任务页里新建、编辑（标题可留空，由正文第一行代取；正文、验收标准、优先级）并按状态推进；新建默认勾选「立即开始」，
  建完就进队列；没有改动、verify 失败或基础设施出错的运行会自动带着原因（以及工单里的评论）重试，最多两次，
  用尽后才停在 **blocked**；重试复用工作树和 Agent 会话，手动重试接着上次继续而不是从头开始；取消任务会清理工作树与面板。
  每个工单仍可选**交付方式**覆盖空间默认：`auto` 自动合并到目标分支、`manual` 停在待审等你确认、`none` 不碰 git（只保留 Agent 的答复，适合调研/问答类工单）；
  在已完成、阻塞或待审的工单下留言会继续对话——把任务重新排队，在同一个 Agent 会话和工作树里带着你的备注再跑一次；也可以手动把工单挪到任意状态。设置 → 来源 里会显示每个中继连接的
  任务服务状态（就绪 / 模块未启用 / 无服务），在服务端开启 `-tasks` 后点任务页的「刷新」会重新探测。
  `roostd tasks` 只是同一套 API 的一个薄 CLI。

- 执行隔离：默认 **Direct** 在空间目录里串行执行（不同空间共用同一目录也互斥）；可选 **Worktree**
  给每个任务独立工作树，同任务多次运行复用。
- 列表 / 队列 / 看板三种视图，外加 **Inbox** 汇总需要你处理的（待审、失败、冲突、完成）与未读计数；
  手机可在 List / Queue / Inbox 间切换。
- 验收与集成分离：`accept` 只把待审任务标为完成，合并与推送是独立动作；冲突进入 `integration=conflict`，
  不自动做破坏性操作、不 force push。
- 重启不重复执行：应用或 roostd 停止时在跑的运行会标成 **interrupted**，等人工重试；`start` 幂等。
- 成果查看：`GET /v1/tasks/{id}/changes`、`/patch` 给出文件、增删行、提交与集成状态；
  详情分 Activity / Changes / Runs。

数据契约、设计取舍见 [docs/TASKS.md](docs/TASKS.md)，给 agent 用的技能见 [skills/roost-tasks/SKILL.md](skills/roost-tasks/SKILL.md)。

## 更新

- 桌面端每天自动检查更新，在 **设置 → 关于** 里一键安装；Android 在应用内下载并拉起安装器。
- 想尝鲜可以在 **设置 → 通用 → 更新通道** 选「包含预览版」。
- GitHub 访问慢时，打开 **设置 → 通用 → 使用国内镜像加速**。
- `roostd` 与应用同版本号，用 `roostd update` 或客户端触发升级；默认更新正式版，加 `-pre-release` 更新预览版，也可以用 `-version <版本号>` 指定具体版本（含预览版）。

## 不打扰你的环境

- 不启动、停止、安装或修改 agent 服务，关掉 roost 后一切留在原地。
- 不读取 agent 数据库；本地历史文件只读，连修改时间都不动。
- 登录凭据保存在系统钥匙串里。
- 草稿、置顶、筛选等属于 roost，与运行时数据分开存放。
- `roostd` 只在你启动时运行，桌面应用不会偷偷拉起后台服务。

## 平台与许可

支持 macOS（Apple Silicon / Intel，13+）、Windows（x86_64 / ARM64）、Linux（x86_64 / ARM64，deb/rpm 或便携包）
和 Android（远程客户端）。桌面端支持签名自动更新。从源码构建：`go build -tags mygo_nowebview -o roost ./cmd/roost`，
打包与交叉编译见 [docs/BUILD.md](docs/BUILD.md)，实现细节与致谢见 [docs/TECHNICAL.md](docs/TECHNICAL.md)。

[MIT + NO CLAUDE（MITNC-1.0）](LICENSE)：对除 Anthropic, PBC 及其关联方之外的所有人按 MIT 条款授权。
它是基于 MIT 的 source-available 协议，不是 OSI 认可的开源协议。
