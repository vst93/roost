# Roost

[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.3+-00ADD8.svg?logo=go)](https://go.dev)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux%20%7C%20Android-lightgrey.svg)](.)

<div align="center">

**把正在跑的 coding agent，收进一个安静的窗口。**

Roost 把 Hermes、Herdr，以及本地保存的 Codex / Claude Code / Pi 对话汇到一个顺眼的工作区：
谁在等你一眼就能看到，对话像聊天一样读，审批和回复顺手完成，需要时一键回到真实终端。

[English](README.md) · [中文](README.zh-CN.md) · [构建与打包](docs/BUILD.md) · [技术说明](docs/TECHNICAL.md)

</div>

<p align="center">
  <img src="docs/screenshots/desktop-chat-zh.png" alt="Roost 桌面端：像聊天一样阅读 agent 对话，直接审批" width="860">
</p>

## 功能一览

Roost 是你已经在跑的 coding agent 和终端的桌面端、手机端客户端。它连到它们本来所在的地方：
不安装、不启动、也不改它们的配置，自己也不运行任何 agent 进程。关掉 Roost，一切留在原地。

- **先看该你处理的。** 会话按「等你处理 / 进行中 / 最近」排好，提醒角标一眼可见，`Cmd/Ctrl+Shift+J` 直接跳到下一条等你的会话。
- **对话像聊天一样好读。** 消息、思考、工具调用和流式回复按顺序排版，不再是满屏终端输出。
- **不用切窗口就能回复和审批。** 审批和澄清请求变成对话里的按钮，点一下就行；也可以直接回复、停止工作。
- **随时回到真实终端。** 任意 Herdr 窗格都能在对话和真实终端之间切换，键盘、鼠标、回滚和全屏程序照常可用。
- **本地历史集中在一处。** 「历史记录」汇总 Pi、Codex、Claude Code 保存的会话，只读浏览，一键交给正在运行的 Herdr 继续。
- **本地、远端、手机都行。** 连本机的服务，连另一台机器，或者用手机随时看进度、审批和回复。

<p align="center">
  <img src="docs/screenshots/desktop-terminal-zh.png" alt="Roost 桌面端：一键切回真实终端" width="860">
</p>

## 无侵入：不打扰你的环境

Roost 只做观察和遥控，不是运行时。这是设计原则，不只是承诺：

- 不启动、停止、安装或修改 agent 服务，自己也不跑任何 agent 进程——只连接你已经运行的东西（Hermes、Herdr）。
- 不读取 agent 数据库；本地历史文件只读，连修改时间都不动。
- 登录凭据保存在系统钥匙串里。
- 草稿、置顶、筛选等属于 Roost，与运行时数据分开存放。
- `roostd` 只在你启动时运行，桌面应用不会偷偷拉起后台服务。

## 任务：把活交出去

上面讲的都是围观你已经运行的 agent。任务是在同一批连接之上的扩展：
不让需求停在一段你得一直盯着的对话里，而是变成一张工单，agent 自己做完，再通过 Git 交付。
它可选——在 **设置 → 通用 → 任务** 里可以关掉。

聊天适合一起摸清问题，不适合把活干完。对话得你一直在场：agent 跑在你盯着的终端里，
结果留在滚动的屏幕上，也没人验证改动到底行不行。演示起来好看，用起来不可靠。

任务把同一个 agent 变成一条工单队列：

1. 你把要做的写进一张**工单**，agent 自己去干。
2. 它在独立的 **git 工作树**里做，分支是 `roost/task-<id>`，干活期间你的工作副本和目标分支都不会被碰。
3. agent 停下来后，Roost 提交成果，在单独的工作树里把它合并进目标分支，并在那里跑空间的 **verify** 命令；
   通过了才更新目标分支。
4. 哪一步没成——agent 中途停了、verify 失败、合并冲突——工单停在**卡住了**或**冲突**，成果原样留着等你。
   不丢弃改动，也从不 force push。
5. 中间可以有一道人工审核：空间可以不自动验收，工单停在**待审**，你验收的正是你看到的那个提交。

<p align="center">
  <img src="docs/screenshots/desktop-tasks-zh.png" alt="Roost 任务：空间、状态和收件箱组成的工单看板" width="860">
</p>

**空间**是工单干活的地方：一个仓库目录、目标分支、使用的 agent（工具、模型、附加参数），
以及这个空间里每张工单都遵守的规则——放在每条 prompt 最前面的工作空间指令、并发上限，
以及可选的 `setup` / `verify` / `cleanup` 命令。挑一个目录，其余默认值自动填好。

**队列保证的事：**

- **重启不会重复跑。** 停机时在跑的工单重启后标为「已中断」，等你手动重试。
- **重试接着上次做。** 没有改动、verify 失败或基础设施出错的运行会带着原因自动重试，最多两次，
  复用同一个工作树和同一个 Agent 会话；手动重试也是从上次停下的地方继续，而不是从头开始。
- **做完的工单还能接着说。** 在卡住、失败或待审的工单下留言，它会带着你的备注重新排队，
  在同一个会话和工作树里再跑一次。也可以手动把工单挪到任意状态。
- **Git 从不硬来。** 提交、验收、合并、推送是空间上各自独立的开关，工单还能覆盖交付方式：
  `auto` 合并进目标分支，`manual` 停在待审等你确认，`none` 不碰 git，只保留 agent 的答复（适合调研或问答）。
- **验收前先看改动。** 每张工单都有「动态 / 改动 / 运行」三个视图，列出文件、增删行数、提交和集成状态。

任务在代码所在的地方跑。桌面端本机不用额外安装就能提供任务服务（应用内嵌了服务，内置中继也能给配对的手机用）；
常开的机器上运行带 `-tasks` 的 `roostd`，或者直接走 SSH 连接。每台机器是独立的环境，环境之间从不混在一起。

### 从命令行使用任务

应用里能做的事，命令行也都有：

```sh
roostd -tasks                       # 显式开启；数据放在配置目录下的 roost/tasks
roostd tasks spaces create -name my-repo -base-dir /srv/my-repo -agent codex -branch main
roostd tasks create -space <space> -title "修一下上传测试的偶发失败"
roostd tasks start <task>
roostd tasks events -task <task>     # 每一次状态变化，按顺序
```

执行隔离可以切换成 **Direct**：在空间目录里一次只跑一张工单。任务页还有**队列**、**列表**和**收件箱**视图，
工单可以设置依赖和优先级，顺序因此有意义。数据契约和设计取舍见 [docs/TASKS.md](docs/TASKS.md)，
给 agent 用的技能见 [skills/roost-tasks/SKILL.md](skills/roost-tasks/SKILL.md)。

## 手机端

手机版（Android）是远程客户端：它不跑 agent，只连回你电脑或服务器上的 Hermes 服务或 `roostd` 中继。
在手机上刷一眼谁在等你、点按钮审批、回复一句、跟进任务，然后在电脑前接着干。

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

1. **连接来源。** 打开「设置 → 来源」，添加正在运行的 Hermes 服务，或开启发现到的 Herdr 连接（保存前可以先点「测试连接」）。刚装好还没配置也没关系：Roost 会用示例数据带你看看界面。
2. **选一个会话。** 从侧栏挑一个对话，像读聊天一样看它做到哪了；开了任务的话，也可以打开任务页交一张工单出去。
3. **回复、审批，或切到终端。** 需要拍板时直接点按钮；想看原始终端就切到「终端」，操作完再切回来。

### 接入 Herdr

Roost 的主要工作流围绕 **Herdr**：Herdr 管理终端窗格和里面的 coding agent，Roost 读取对话、发送回复，
并随时切回真实终端。Roost 不会安装、启动或改动 Herdr，只连接你自己运行的那一个。

```sh
curl -fsSL https://herdr.dev/install.sh | sh   # macOS / Linux，或 brew install herdr
herdr
```

Windows 可用 `irm https://herdr.dev/install.ps1 | iex` 安装。装好后在项目目录运行 `herdr`，在窗格里启动 agent，
再到「设置 → 来源 → 本地服务」开启连接即可。首次打开 Roost 会有分步引导，菜单里也能重新打开。

### 可以连接什么

| 来源 | 可以做什么 |
|---|---|
| **Hermes** | 阅读、回复、审批与澄清、停止工作——走官方接口和事件流 |
| **Herdr TUI** | 读取 Agent 对话，在选中的窗格里回复、停止、打开终端 |
| **Herdr Core** | 在能力允许时读取并控制终端会话 |
| **ACP** | 使用已配置的本地 ACP 适配器的能力 |
| **Codex / Claude Code / Pi 历史** | 只读浏览已保存的对话，可在本地 Herdr 中继续 |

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

## 更新

- 桌面端每天自动检查更新，在 **设置 → 关于** 里一键安装；Android 在应用内下载并拉起安装器。
- 想尝鲜可以在 **设置 → 通用 → 更新通道** 选「包含预览版」。
- GitHub 访问慢时，打开 **设置 → 通用 → 使用国内镜像加速**。
- `roostd` 与应用同版本号，用 `roostd update` 或客户端触发升级；默认更新正式版，加 `-pre-release` 更新预览版，也可以用 `-version <版本号>` 指定具体版本（含预览版）。

## 平台与许可

支持 macOS（Apple Silicon / Intel，13+）、Windows（x86_64 / ARM64）、Linux（x86_64 / ARM64，deb/rpm 或便携包）
和 Android（远程客户端）。桌面端支持签名自动更新。从源码构建：`go build -tags mygo_nowebview -o roost ./cmd/roost`，
打包与交叉编译见 [docs/BUILD.md](docs/BUILD.md)，实现细节与致谢见 [docs/TECHNICAL.md](docs/TECHNICAL.md)。

[MIT + NO CLAUDE（MITNC-1.0）](LICENSE)：对除 Anthropic, PBC 及其关联方之外的所有人按 MIT 条款授权。
它是基于 MIT 的 source-available 协议，不是 OSI 认可的开源协议。
