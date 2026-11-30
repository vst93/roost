# R28 失败队首的重试动作

## 缺陷

`queue.failed` 的原句是「Delivery failed. Retry sends this message again; the rest of the
queue stays paused until you resume it.」，但失败队列上的按钮只有「Take it back」和一个
**禁用的**「Resume…」——`resumeQueue` 在 `Failed != ""` 时直接返回（这是对的：失败的请求
可能已经送达，不能无声重发）。于是**文案承诺了一个不存在的动作**，唯一出路是把消息取回到
草稿再手动发一次，而这会占用/覆盖正在编辑的草稿。

## 交付

- `retryFailedHead(k, expected)`：仅当「当前会话 + 队首仍是那条 + 确有失败记录 + 不在途 +
  队列就绪」时成立；先清失败记录，再走 `startRetry` 的同一套标记纪律（先写盘、单次传输调用、
  无通道回退）。
- `startRetry` 成功只出队一条，并把 `QueuePaused` 保持为真——重试**不释放**后面的消息。
- UI：失败状态显示「Retry this message…」→ 二次确认「I checked — retry this message」/
  Cancel；确认前不发、取消不改任何东西；失败状态不再同时显示不可用的「Resume…」。
- 文案同步改为「重试只会再发这一条；其余队列保持暂停」，中英各一条，另加确认与警告两条。

## 判据

| 门 | 内容 |
|---|---|
| G0 `TestFailedQueueOffersRetry` | 失败队列出现 `queue.retry`，且不再出现 `queue.resume` |
| G1 `TestRetrySendsTheHeadOnceAndKeepsTheRestPaused` | 点 Retry 不发；再点确认只发一次；队首出队、`[TAIL]` 仍在且 `QueuePaused` 为真；失败记录清空 |
| G2 `TestRetryRefusesWhenTheQueueIsNotReady` | 会话不可发（阻塞、有待回答请求）时拒绝，磁盘不变、零发送 |

## 有牙

父提交 `f110b73` 上 G0 红：输出里那句「Delivery failed. Retry sends this message again」
旁边只有「Resume…」（`parent-red.txt`）。

## 已知限制

- 重试不判断「上一次是否其实已经送达」——app 无法知道。二次确认的文案明说这一点，
  真正的核对仍在原运行时里做。
- 只有当前选中会话的队列条提供重试；跨会话队列总览仍只提供查看/暂停/移除（那是有意的：
  总览不承担投递动作）。
- 未测真实传输在重试时的时序；`-race` 下本包的既有 `waitLoad` 测试辅助有数据竞争（父提交
  也有，与本轮改动无关），已在台账如实记录，未在本轮修。
