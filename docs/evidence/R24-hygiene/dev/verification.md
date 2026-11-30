# R24 文档与仓库卫生

## 改了什么

| 项 | 前 | 后 |
|---|---|---|
| README 测试计数 | 「runs 80 tests」 | 「303 tests (381 counting subtests), 18 packages」，与实测一致 |
| README 架构图 | 缺 `internal/discovery`，缺 `internal/d0` | 两者都列出 |
| README 的 `roostd` hub 段落 | 说「经 hub 中继，手机也这样连」 | 明说中继与手机配对不在本二进制里，远端只有直连 HTTPS/WSS |
| README → `docs/REWRITE-PLAN.md` | 死链 | 指向 `docs/legacy/REWRITE-PLAN.md` |
| `docs/POSITIONING.md` 的 11 处 `M###-*.md` 与 `PLAN.md` | 全部死链 | 全部指向 `docs/legacy/` |
| `cmd/_tt.go` | 被跟踪的 mygo 终端 playground `main` | 删除（`go build ./...` 不受影响） |
| `cmd/roostd/`、`internal/hub/` | 重写后留下的空目录 | `rmdir` |
| 21 个已合并 `iter/*` 分支 | 本地 + 远端各一套 | 全部删除；清单与逐支 head 记在 `docs/ledger/HYGIENE.md` |
| 10 个 `/tmp/roost-*` worktree | 工作区干净的临时树 | 全部 `git worktree remove` |

保留 `legacy/asuka`（旧实现归档快照）与 `docs/ledger`（需求池待并入，见 R25）。

## 新门

`internal/d0/docs_test.go` 的 `TestDocLinksResolve`：遍历 `README.md` 与 `docs/**.md`
（不含 `legacy/`、`evidence/`——历史记录不重写），要求每个相对链接在磁盘上存在，
并断言「至少检查到 20 条链接」，防止匹配器坏掉后恒真。

| 证据 | 内容 |
|---|---|
| `links-green.txt` | 31 条相对链接 / 24 份文档 / 0 失效 |
| `deadlink-red.txt` | 把 README 的 `docs/DESIGN.md` 改成 `docs/GONE.md` → 红；还原 → 绿 |
| `repo-cleanup.txt` | 清理前后的分支与 worktree 列表 |

## 已知限制

- 链接门只检查路径存在，不检查锚点（`#section`）是否真的存在。
- 不检查文档里写的事实是否过时——例如某段说「X 尚未实现」而 X 已实现；这类仍需评审。
- 未在 CI 之外引入 markdown linter；`go test ./...` 已包含该门。
