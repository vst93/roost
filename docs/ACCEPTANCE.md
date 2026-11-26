# 验收记录

> 2026-11-26 · 对应目标「持续迭代和优化整体，到达正式产品级别」
> 每一条都写明证据，或如实写明未验及原因。未验的不算已验。

## 怎么复跑

```sh
export GOPROXY=https://goproxy.cn,direct GOTOOLCHAIN=auto GOSUMDB=sum.golang.google.cn

go build ./... && go vet ./... && go test ./...      # 单元测试，无窗口无网络
go test -tags live ./internal/adapter/...            # 对真实运行时，跳过没有的
ROOST_SHOTS=/tmp/shots go test ./internal/app -run TestShots   # 窗口渲染成 PNG

scripts/smoke/hermes-live.sh        # 只读：health/错令牌/列表/正文/404
scripts/smoke/hermes-live-write.sh  # 写入侧的前置检查（ws ticket）
scripts/smoke/herdr-live.sh         # herdr socket 的 8 项契约
```

## 六条成功标准的证据

### 1. Hermes 实机验收（鉴权 / 列表 / 正文 / 流式 / 审批 / 澄清 / 停止）

**已验**，对真实 `hermes 0.23.4`（127.0.0.1:9119，`auth_required=true`）：

| 项 | 证据 |
|---|---|
| 鉴权 | `providers=[basic, session-token]`；`X-Hermes-Session-Token` 与 `Bearer` 都返回 200；错令牌 401 且错误可读 |
| 列表 | 100 个会话，`id/title/cwd/message_count/last_active/model` 字段全部核对吻合 |
| 正文 | 一个 294 条消息的会话解析出 445 个事件（26 message / 121 thinking / 298 tool） |
| 流式 | 自建会话里发出 `ROOST_LIVE_OK`，收到 6 个 delta，完成帧 13 字节 |
| 停止 | `session.interrupt` 接受；结束后再停返回 `stale_generation`，已按「那一轮已结束」处理 |
| 审批 / 澄清 | **只在契约层核对**：`approval` 服务器请求的 `ApprovalResult{choice}` 与 `ApprovalChoice{once,session,always,deny}` 已对齐；`clarify` 的 `questions[].choices` 映射已有单测。**没有在真实例上触发过一次审批**——那需要一个会请求审批的工具调用，本轮没有构造 |

只用了自建会话（`roost live probe`），没有 resume、prompt、interrupt 或回答任何既有会话。

### 2. herdr 实机验收

**已验**，对真实 `herdr 0.9.5`（`~/.config/herdr/herdr.sock`）：

- `agent.list` 回 1 个 agent（pi · tui · working）
- `agent.read` 读到 5242 字节滚动缓冲，`truncated` 字段存在
- 未知 pane 被拒为 `agent_not_found`
- 窗口里运行时徽标显示 `pi · tui`
- 会话文件路径接通：同一个 pane 从 653 字节屏幕变成 **1770 个事件**（909 消息 + 641 工具调用）

**未验**：`hc serve`（herdr-core）。本机没有安装 `hc`，也没有 core socket。core 适配器只有 fake server 的测试覆盖。

**未做**：真的往用户 pane 里打字。契约层验证了 `agent.prompt{target,text}` 与 `agent.send_keys{target,keys}` 的字段名，但没有向一个活着的终端输入——那是用户正在用的 pi 会话，D0 第 6 条不允许。

### 3. 实机暴露的缺陷都已修复并有回归测试

实机验收一共抓到 **11 个只有真实运行时才暴露的缺陷**，每个都有测试守着：

| # | 缺陷 | 修法 |
|---|---|---|
| 1 | `session.create` 的 `source` 被拒 | 从 `"roost"` 改为枚举里的 `"gui"` |
| 2 | `prompt.submit` 缺 `input_id` | 每次提交生成 uuid v4 |
| 3 | `session.interrupt` 缺 `execution_generation` | 停止前重读 generation；`stale_generation` 视为「已经停了」 |
| 4 | RPC 错误丢掉 `data`，只剩 `invalid_params` | 把 kind/detail/field/hint 一并带出 |
| 5 | cron 会话的系统提示显示成用户消息 | 识别为 notice |
| 6 | `agent.read` 参数名错 | `target` + `source`（visible/recent/recent_unwrapped/detection） |
| 7 | `agent.read` 结果读错层 | 文本在 `read.text` 下 |
| 8 | `agent.prompt` 参数名错 | `target` + `text` |
| 9 | herdr 标题字段错 | `terminal_title`，不是 `title` |
| 10 | 列表顺序与服务端不一致 | `Updated` 改用 `last_active` 优先 |
| 11 | 裸 X 下建托盘阻塞主线程 | Linux 上要求 `XDG_CURRENT_DESKTOP` 才建托盘 |

另外修了 5 个单元测试层就能发现的缺陷：流式完成帧重复追加、停止不通知界面、`AtEnd()` 对短正文恒真、审批选项重复渲染、设置页右侧编辑时左侧列表为空。

### 4. 产品级缺口

| 项 | 状态 | 证据 |
|---|---|---|
| 应用图标 | ✅ | `tools/icongen` 用代码画；deb/rpm/tar 内 256/512 规范路径；`.desktop` 带图标 |
| 单实例锁 | ✅ | 第二个实例 exit=0，只留一个进程 |
| `roost://` 深链 | ✅ | `roost://session/demo/s2` 在运行中的窗口打开了对应会话；四种链接有单测 |
| 托盘未读数 | ✅ | 菜单栏图标 + 标题数字；`trayIcon()` 有 PNG 断言 |
| 未读状态 | ✅ | 侧栏数字徽标、标题「N 新」、打开即清零；5 个单测覆盖隔离与计数规则 |
| herdr 会话文件读取 | ✅ | 同一 pane 从屏幕快照变成 1770 个结构化事件 |

### 5. 三平台打包与自动更新

**已产出**（`mygo build -platform darwin/universal,windows/amd64,linux/amd64`）：

```
dist/darwin-universal/roost.app      AppIcon.icns、CFBundleShortVersionString 0.3.0、CFBundleURLSchemes=[roost]
dist/windows-amd64/roost.exe         15.2 MB + ghostty-vt.dll
dist/linux-amd64/                    deb 6.9 MB、rpm 6.9 MB、tar.gz 6.9 MB、PKGBUILD、install.sh
dist/SHA256SUMS
```

版本与 `mygo.json` 的 `0.3.0` 一致。

**已完成**：`v0.3.0` 已发布到 `vst93/roost`（私有仓库），9 个产物：

```
roost_0.3.0_amd64.deb                 6.9 MB
roost-0.3.0-1.x86_64.rpm              6.9 MB
roost-0.3.0-linux-amd64.tar.gz        6.9 MB
roost.exe                            15.2 MB
roost-macos-universal.zip            13.3 MB
update-linux-amd64.json               签名清单
update-windows-amd64.json             签名清单
update-darwin-universal.json          签名清单
SHA256SUMS
```

验证方式：用 `gh release download` 把 `update-linux-amd64.json` 从 release 拉下来，版本 `0.3.0`、URL 指向该 release 的 tar.gz、`signature` 存在。所以自动更新这条链路是真的通的，不是配置看起来对。

`scripts/release.sh` 把打包与发布收成一条命令（`--dry-run` 只构建并列产物）。

**未完成**：
- **平台签名**：macOS 公证需要开发者证书与 `xcrun notarytool` 凭据；Windows 需要代码签名证书。两者都不在这台机器上。注意这与更新签名不同：更新清单已经用 Ed25519 私钥签过名，缺的是「操作系统信任这个 app」的那一层。
- **CI 在 GitHub 上跑过**：`.github/workflows/ci.yml` 已写（三平台 test、live 冒烟、六目标交叉编译、窗口截图产物），本地用同样的命令逐条跑通，但没有在 GitHub Actions 上实际执行过。

### 6. 移动端保持可编译

**部分验证**。本机是 Linux，没有 Xcode 也没有 NDK，所以 `cmd/roost` 的移动端目标编译不了（缺工具链）。

能做的是平台无关的那几层：`internal/{core,view,adapter,store,client,i18n}` 在 `GOOS=ios GOARCH=arm64 CGO_ENABLED=0` 与 `GOOS=android GOARCH=arm64` 下**都编译通过**，说明领域模型、适配器与视图逻辑没有绑定桌面。剩下的是 `cmd/roost` 里 mygo 的移动端宿主，需要 Xcode / NDK 才能验。

移动端打包本轮不做（目标里写明的范围）。

## 数字

- 单元测试：**107 个**，13 个包，无窗口、无网络、无 GPU
- 实机测试：hermes 7 项、herdr 3 项（`-tags live`）
- 代码：约 12k 行 Go（含测试）
- 适配器：hermes / herdr-tui / herdr-core / history(pi,codex,claude) / fake

## 下一轮该做什么

1. 构造一次真实的审批与澄清（需要触发一个会请求审批的工具），把第 1 条补成实机全绿。
2. 装 `hc`，验 herdr-core 的实机链路。
3. 打 tag 发 release，让自动更新真的能拉到东西。
4. 拿到签名证书，把 macOS/Windows 的分发补齐。
5. 移动端：需要 Xcode 与 NDK，或一个能跑两者的 CI。
