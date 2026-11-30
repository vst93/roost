# 仓库卫生记录

## 2026-12-01（R24）分支与 worktree 清理

### 已合并的 `iter/*` 分支（全部 delete）

下列 21 个分支的提交都已包含在 `main` 里（`git branch --merged main` 逐一核对，
每支的 head 就是 `docs/ledger/INDEX.md` 里记的那个结轮提交，没有额外未合提交）：

```
iter/r1-readonly            e70b8e0
iter/r2-events              1f8c0df
iter/r3-offline             3072389
iter/r4-entry               e0e6628
iter/r5-shot-gates          de9a182
iter/r6-root-geometry       cb12c6a
iter/r7-small-text-contrast cb12c6a
iter/r8-focus-contrast      bbf76bb
iter/r9-keyboard-queue      f2b6fbd
iter/r10-sources            cd4f666
iter/r11-composer           2dabc37
iter/r12-polish             0c2493b
iter/r13-header-menu        6a9869c
iter/r14-states             e120bec
iter/r15-find               03ddaeb
iter/r16-queue              8a2b988
iter/r17-taborder           4d736f9
iter/r18-transcript         a76ab9d
iter/r19-askcard            a223c98
iter/r20-ledger             be4e666
iter/r21-focusring          be4e666（空分支）
```

结论：删除（本地 + `origin`）。分支名与轮次记录的对应仍留在 `INDEX.md`，删除分支不丢信息。

### 保留

| 引用 | 为什么留 |
|---|---|
| `legacy/asuka`（`2a00569`，本地与远端都有） | Asuka 旧实现完整快照，`docs/legacy/` 的 340 份里程碑文档要靠它对照；`fb89ae3` 的提交说明把它写成了正式归档位置 |
| `docs/ledger`（`72ffe9e`） | 需求池/未验/流程内容尚未并入 main（见 R25），并完再删 |

### 残留 worktree（全部 remove）

`git worktree list` 里 10 个 detached worktree 都在 `/tmp` 下、工作区干净，是之前逐轮
「对照父提交」时留下的临时树，没有任何未提交内容：

```
/tmp/hit-before        acb6310
/tmp/roost-before      9d3f476
/tmp/roost-glyph       e74b89e
/tmp/roost-m236-before 23f896f
/tmp/roost-m240-prev   970d2a5
/tmp/roost-m260-before b68617d
/tmp/roost-v1-before   0a32718
/tmp/roost-v13-before  acb6310
/tmp/roost-v2-before   23f896f
/tmp/roost-v261        acb6310
```

结论：`git worktree remove --force` 逐个清除；它们指向的提交都在 main 历史里，不丢代码。

## 2026-12-01（R24）其他清扫

| 项 | 处理 |
|---|---|
| `cmd/_tt.go` | 删除：一个 800×600 的 mygo 终端 playground `main`，被 git 跟踪但从不参与构建，`go build ./...` 不受影响 |
| `cmd/roostd/`、`internal/hub/` | 两个空目录（`fb89ae3` 删文件后留下的壳），已 `rmdir`；`git ls-files` 里本就没有内容 |
| `internal/adapter/herdrtui` 的 `var _ = exec.Command` 与空 `os/exec` 导入 | R23 已删（规则 10 抓出的真实违规） |
| README 的 hub 段落 | 改写：写明 `roostd` 中继与手机配对不在本二进制里，只有直连 HTTPS/WSS 一条远端路径 |
