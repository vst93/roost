# R43 `liveStatus` 的四条规则第一次有测试

## 缺口

一个既能轮询（`List`）又能推送（`Watch`）的来源会同时说两件事：一分钟前列出的列表说
「idle」，一秒前推来的通知说「working」。`liveStatus` 是解决这个冲突的地方，它由四条规则
维护：

1. 推送的状态在后续列表刷新时优先（`mergeLocked` 里那处 `CapWatch` 检查）；
2. 助手回复事件意味着「working」，但已 blocked 时不能覆盖；
3. 推来一个请求 → blocked；答完最后一个 → 回到 working（不是 idle）；
4. 只有推送来源适用：纯轮询来源的列表就是真相。

四条都没有测试，而这四条决定的正是界面最容易骗人的两件事：**看起来结束了其实还在写**，
和**看起来在忙其实早结束了**。

## 交付

`internal/client/live_status_test.go` 四条，外加一个把「列表刷新」按 `Refresh` 的顺序
（先设 blocked，再 merge）复现的辅助 `mergeLikeRefresh`——只调 `mergeLocked` 测不到真实路径。

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| `mergeLocked` 不再检查 `CapWatch` | `a poll-only source ignored its own list: "working", want idle` | `no-capwatch-guard-red.txt` |
| 助手事件不再记成 working | `a reply event did not survive the next poll: "done", want working` | `no-event-rule-red.txt` |

## 过程中修正的四处测试自身问题（都记在这里，因为它们都是「测试差点没测到东西」）

1. 夹具用 `s1`——它自带一个待回答请求，`blocked` 会盖掉被测状态。改用无请求的 `s4`。
2. `fake.World.Caps()` 默认包含 `CapWatch`，所以「纯轮询来源」最初根本没被造出来；必须显式
   `w.Limited = core.CapList|core.CapRead`。
3. 「事件即 working」最初只断言了可见状态——而 `apply` 本身就会写可见状态，删掉规则仍然
   通过。改为「下一次轮询说 idle 之后仍保持 working」，这才是 `liveStatus` 的作用。
4. 第一版在 `Watch` 的 goroutine 与测试之间裸读 `src.emit`，`-race` 立刻报；改为加锁读取
   （`push()`）。

## 已知限制

- `mergeLocked` 里的 `pendingForLocked → blocked` 与 `Refresh` 里那段重复：删掉前者，测试
  仍然通过，因为 `Refresh` 已经先设过。属于冗余而非缺陷，未在本轮改动（改它需要先证明没有
  其他调用方依赖）。
- 未覆盖 `Removed` 通知清除 `liveStatus` 的分支。
- 未测重连后 `liveStatus` 是否应当清空：当前实现保留，这可能是真问题，但没有证据不敢改。
