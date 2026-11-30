# R26 队列三种投递状态不再共用一句话

## 发现的缺陷

`queueReason` 把两件事写在同一个 case 里：

```go
case a.draining[k] || st.QueueSending:
    return S("queue.inFlight")   //「Sending the first message now…」
```

`draining` 只活在内存里；`QueueSending` 是**发请求前写盘、拿到结果后才清**的标记。
于是进程在两者之间退出（崩溃、强退、断电）后，磁盘上留下标记而没有在途请求，
窗口会永久显示「**Sending the first message now. The queue is locked until it finishes**」——
一句永远不成立的陈述，而人真正需要知道的是「到底送到了没有」。

## 现在的三种措辞（都能从磁盘独立观测）

| 状态 | 判据 | 文案 |
|---|---|---|
| 在途 in flight | 本进程 `a.draining[k]` 为真（由 `startQueue` 设置） | `queue.inFlight`「Sending the first message now…」 |
| 未确认 uncertain | 只有 `QueueSending` 标记、没有在途 | `queue.uncertain`「Delivery is unconfirmed. Automatic sending is paused; check the runtime before resending.」 |
| 确定失败 failed | `Failed`/`FailErr` 非空 | `queue.failed`「Delivery failed. Retry sends this message again…」 |

实现：`queueDeliveryOf()` 给出状态枚举，`queueReason()` 只负责翻译；
`readingFocus` 与 `composerDelivery` 的既有文案不变（它们本来就按「send marker ⇒ 不确定」处理）。

## 证据

| 文件 | 内容 |
|---|---|
| `overview-text.txt` | 真实 `queuesView` 的文本层：OLD（遗留标记）行显示 unconfirmed、FAIL 行显示 failed、PAUSE 行显示 paused，三者互不相同 |
| `overview-1240.png` | 同一帧的图像（1240×820） |
| `old-behaviour-red.txt` | 把 `queueDeliveryOf` 退回 R26 之前的单个 case 后，新门失败 |

夹具全部来自 `local.Update` 写入的磁盘状态（不伪造 `a.draining`），另加一个
`a.draining[k]=true` 的内存情形单独断言——这是唯一无法从磁盘观测的状态，也正是
本次区分的关键。

## 已知限制

- 未在崩溃恢复的真实进程上验证（需要真的在发送中途 kill 进程）；这里验证的是
  「磁盘只剩标记时读出来的话」。
- `queue.uncertain` 只说「未确认」，不判断是否真的送达——app 无法知道，也不应该猜。
- 未改动 store 格式、发送语义与底层传输；「不自动重发」由既有 `startQueue` 守卫保持，
  `TestLeftoverMarkerStaysUnsendable` 盯着它。

## 父提交上也红

同一份测试放到父提交 `8e1db33` 上：

```
--- FAIL: TestQueueStatesSpeakDifferently
    G0 leftover marker -> "Sending the first message now. The queue is locked until it finishes…"
    G0 a sending marker left by a previous process reads as "Sending the first message now…": nothing is sending it
```

说明这条门测的是本次修复，而不是恒真条件。
