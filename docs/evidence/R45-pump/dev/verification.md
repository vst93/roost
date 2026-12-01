# R45 `pump` 的两种结局第一次有测试

## 缺口

R42 的已知限制写着「未覆盖重连退避与 `pump` 的 watch 分支（需可控失败注入与 fake clock，
本轮未引入）」。这句话把两件事混在一起：**退避计时**确实需要 fake clock，但 `pump` 的
两种结局**不需要**——它们只要一个会失败的 watch：

```go
case err := <-watchDone:
    return err        // 失败：把运行时的原因记下来
```

这两条结局决定用户看到什么：运行时断开时要显示它自己给的原因（而不是静默变灰），
窗口正常关闭时**不能**显示成「连接失败」。

## 交付

| 测试 | 守什么 |
|---|---|
| `TestAFailingWatchFailsTheConnection` | watch 的错误成为连接的错误，且 `errors.Is` 能追到原因 |
| `TestACleanlyEndedWatchIsNotAFailure` | ctx 结束时 watch 返回 nil → pump 返回 nil → 不记失败 |
| `TestAPollOnlySourceStaysConnected` | 没有 Watch 接口的来源走 ticker 分支，不会立刻结束 |
| `TestANoticeFromAReplacedClientIsDropped` | 关闭后到达的通知不再折进状态（与 app 侧「被替换的 client 不再写新状态」同一条规则，这里在源头守） |

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| watch 的错误被吞（`pump` 返回 nil） | `a failing watch was not recorded with its cause; last error seen: ""` | `swallowed-error-red.txt` |
| 去掉回调里的 `ctx.Err()` 守卫 | `a notice from a closed client was folded into its state` | `stale-notice-red.txt` |

## 过程中修正的两处测试自身问题

1. `pumpClient` 原本等 `StateConnected`，但 watch 立刻失败时这个状态根本来不及被看到——
   5 秒超时。改为等「连接已建立（Adapter 非空）」。
2. 第一版断言「观察时状态仍为 failed」也错：`run()` 在失败后按 1s 退避重试，重试的 `List`
   会成功并短暂置回 connected。改为断言「失败**曾被记录**且原因可追」——这才是那条代码
   真正保证的事。

## 已知限制

- **仍未覆盖退避本身**（1s → 2s → … → 30s 封顶）：需要注入时钟，本轮未引入 fake clock。
- 未覆盖 ticker 分支 5 秒刷新的实际触发（测试只断言「没立刻失败」）。
