# R47 `mergeLocked` 的 pending 分支**不是**冗余

## 起点

R43 的已知限制里留了这一条（唯一还没追的）：

> `mergeLocked` 的 pending→blocked 与 `Refresh` 的重复；删前者测试仍过（冗余，未改）。

「删掉测试仍过」是因为当时**没有测试覆盖它**，不是因为它是冗余——这正是 R43 那句记录的
推理错误。查两条调用路径：

| 路径 | 是否先设 blocked |
|---|---|
| `Refresh`（客户端主动刷新） | 是，在调用 `mergeLocked` 之前有一段同样的循环 |
| `pump`（连接生命周期里的列表） | **否**，设完 `Source`/`Writable` 直接 merge |

所以 `pump` 路径完全依赖 `mergeLocked` 里那个分支。若删掉它，一个有待回答请求的会话在
下一次列表刷新后会显示成 idle——用户会以为 agent 没在等他，而它其实正卡着。

## 交付

`internal/client/pending_merge_test.go` 两条：

| 测试 | 守什么 |
|---|---|
| `TestAMergeKeepsAPendingRequestBlocked` | 走 `pump` 的路径（不预置）合并列表后，会话仍是 blocked 且 pending=1 |
| `TestAMergeClearsPendingOnceAnswered` | 请求答完后合并，不再报 pending（防「只加不清」） |

夹具用 `noPendingFake`（`Pending()` 恒为空），否则 stock fake 预置的请求会掩盖差异。

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| 删掉 `mergeLocked` 的 pending 分支 | `the merge reported 0 pending request(s), want 1` | `no-branch-red.txt` |

## 过程中自查出的一处测试错误

第一版测试构造的列表行没有 `Source` 字段，而 `Session()` 是按 `Source + ID` 匹配的，
于是断言读到空会话、误报「合并后变 idle」。`pump` 自己会设置 `Source`，测试也必须照做。
修正后转绿——**如果我当时信了第一次的红，就会把一个不存在的 bug 写进报告**。

## 已知限制

- `Refresh` 里那段与 `mergeLocked` 重复的循环仍在。删掉它能简化，但 `Refresh` 的调用方
  可能依赖「merge 之前状态已被更新」（`notify` 在之后触发）。本轮只证明 merge 分支必要，
  没有动 Refresh。
- 未覆盖「同一会话多个待回答请求」的计数（`pendingForLocked` 的返回 >1 情形）。
