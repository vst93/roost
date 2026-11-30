# R23 D0 源码级检查

## 起点

`docs/PRINCIPLES.md` 曾链接 `../internal/d0/d0_test.go` 与 `process_linux_test.go`，声称
「D0 源码检查约束生产 Go 代码」。两个文件在 `fb89ae3`（mygo 重写）里被删除，文档却继续
宣称有门——**这是文档宣称、实际不存在的门**。本轮重建为可运行的检查，并把文档改成与代码一致。

## 现在的规则（`internal/d0/d0_test.go`）

扫描 `cmd/`、`internal/`、`scripts/`、`tools/` 全部非测试 Go 文件，解析 AST（只取标识符与
字符串字面量，注释不计）：

| 测试 | 规则 | 现状 |
|---|---|---|
| `TestD0ScannerSeesTheTree` | 守卫的守卫：真的读到了树 | 75 文件 / 5840 字面量 / 522 import |
| `TestD0Rule1OnlyRoostWritesUnderItsOwnDirectory` | 写盘只有 6 个白名单文件，且不命名别人的配置目录 | 通过 |
| `TestD0Rule2NoEnvironmentOrProxyInjection` | 无 `os.Setenv`/`Unsetenv`、无 `*_proxy` | 通过 |
| `TestD0Rule4NoBehaviourChangingFlags` | 无 `--yolo`/`--dangerously`/`--full-auto`/模型旗标 | 通过 |
| `TestD0Rule4ApprovalIsTheRuntimesChoice` | `yolo` 字段只许出现在透传它的那个文件 | 通过 |
| `TestD0Rule5NoOneElsesDatabase` | 无 sqlite 导入、无 `state.db` | 通过 |
| `TestD0Rule10RoostStartsNoProcess` | 无 `os/exec`、`os.StartProcess`、`syscall.Exec` | 通过（见下） |
| `TestD0RulesCoverTheWholeTree` | 新顶层 Go 目录必须加进 `walked` | 通过 |

## 顺带清掉的真实违规

`internal/adapter/herdrtui/herdrtui.go` 末尾有 `var _ = exec.Command` 与一个空的
`os/exec` 导入——为了保住导入而写的占位，代码里并没有启动任何进程。规则 10 不允许
`os/exec` 出现，已删除导入与该行。这是本轮唯一的产码改动，行为不变。

## 违规对照（每条都验过会红）

见 `violations-red.txt`：每次临时改一个生产文件，跑完立刻还原。
`-overlay` 在这里不适用，因为 d0 直接读磁盘解析 AST，而非走编译器。

| 注入的违规 | 结果 |
|---|---|
| `os/exec` + `exec.Command` | rule 10 报两处（调用点与 import） |
| `os.Setenv("http_proxy", …)` | rule 2 报两处（Setenv 与 proxy 名） |
| 在 `internal/client` 里加 `os.WriteFile` | rule 1 白名单不符 |
| writer 里写 `"/.claude/x"` | rule 1 命名他人目录 |
| 直接字面量 `"state.db"` | rule 5 |
| `const x = "--yolo"` | rule 4 |
| `"yolo"` 出现在 `hermes/ws.go` 之外 | rule 4 透传文件约束 |
| 新增顶层 `newpkg/` | `TestD0RulesCoverTheWholeTree` |

还原后 `go test ./internal/d0` 回到 ok（脚本最后一行）。

## 已知限制（已写进 PRINCIPLES.md）

- 只看字面量，拼接可绕过：自查脚本里 `"state" + ".db"` 就没被 rule 5 抓到（本文件自己的
  `sqliteFile` 正是这么拼的，因此这条规则对「有意规避」无效，只防顺手写错）。
- 看不见同一个 map 键被赋 `true`（`params["yolo"] = true`），rule 4 只约束字面量位置。
- 只覆盖 Go 源码；`docs/` 下的脚本、workflow 与运行期行为不在其中。
- 旧的 `process_linux_test.go`（Linux 进程树检查）**没有恢复**，PRINCIPLES.md 已如实写明
  它当前不存在。
