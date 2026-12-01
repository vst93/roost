# R44 补上 `liveStatus` 的两条生命周期规则

## 缺口

R43 给 `liveStatus` 的四条「内容」规则加了测试，并在已知限制里写下两个没测到的分支：

> - 未覆盖 `Removed` 清除 `liveStatus` 的分支。
> - 未测重连后是否应清空 `liveStatus`：当前实现保留，这可能是真问题，但无证据不敢改。

查过实现后，第二条的答案是**实现会清**，只是没有测试：

```go
func (c *Client) fail(id core.SourceID, err error) {
	for k := range c.liveStatus {
		if k.Source == id { delete(c.liveStatus, k) }
	}
}
```

所以本轮既有「补测试」，也纠正了 R43 那句「当前实现保留」的记录——**它错了**。

## 交付

| 测试 | 守什么 |
|---|---|
| `TestAFailureDropsThatSourcesLiveStatus` | 一个来源失败时丢掉它自己的状态；**别的来源不受牵连** |
| `TestARemovalDropsTheLiveStatus` | 推送的 `Removed` 清掉该条；且之后列表再报同一个 ID 时，列表是权威，旧值不会回来 |

## 判据与变异

| 变异 | 结果 | 文件 |
|---|---|---|
| `fail()` 不再清空该来源 | `a failed source kept its pushed status` | `fail-keeps-red.txt` |
| `Removed` 不再清除 | 测试超时失败（`waitFor` 等条件永不成真） | `removed-keeps-red.txt` |

## 为什么要断言「别的来源不受牵连」

清理是按来源遍历的，很容易顺手写成清空整张表。那样一个来源断线就会让所有来源的状态退回
列表值，表现为：另一台机器上正在跑的 turn 突然显示为已完成。这条断言把「按来源」这个
限定条件钉住。

## 已知限制

- 仍有一处未覆盖：`mergeLocked` 里 `pendingForLocked → blocked` 与 `Refresh` 中同段逻辑
  重复（R43 已记），删掉前者测试仍通过。属冗余，未改动。
- `fail()` 同时清 `c.status[id]`，那是错误文本；本轮只断言 `liveStatus`。
