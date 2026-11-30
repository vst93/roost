# R30 队列确认绑定到会话与队首

## 缺陷

「I checked — resume」/「I checked — retry」是 roost 唯一需要用户作保的地方——它无法自己
判断请求是否已经送达。而这条确认存成窗口上的两个裸 bool：

```go
queueConfirm bool
queueRetry   bool
```

于是**在 A 队列打开确认、切到 B 会话后，确认仍然开着**：B 的队列条会显示「Check the original
runtime…」和「I checked — resume」，指的是 B 的一条没人看过的消息；点它就直接解除 B 的暂停。

实测（R30 探测）：`confirm flag while on B: true` → `B paused before: true` →
`B paused after resume call: false`。

## 交付

- `queueConfirmState{kind, key, head}` 取代两个 bool：`open(k, head)` 同时核对会话与队首文本。
- 两处打开确认都记录 `kind`（resume / retry）与会话/队首；UI 只在 `open()` 为真时渲染
  对应确认，两 kind 不共用控件。
- 所有重置点（开新会话、设置重连、队列详情移除、切阅读布局、取回队首）改为清空结构体。

## 判据

| 门 | 结果 |
|---|---|
| G0 `TestConfirmationDoesNotFollowTheSession` | A 打开确认 → 切到 B：B 不显示确认、B 保持暂停、A 也保持暂停，B 仍有自己的 Resume… 入口 |
| G1 `TestConfirmationFollowsItsHead` | 队首变化后确认不再显示，也不认新的队首 |
| G2 `TestRetryConfirmationIsSeparate` | 打开的 resume 确认不会画出 retry 确认；清空后 retry 确认记录 kind/key/head 正确 |

## 有牙

把 `open()` 退回只看 `kind`（等价于原来的 bool）后，G0 与 G1 同时红：
`the stale confirmation now claims B's head` / `still offers to resume a message that is no
longer the head`（`mutation-red.txt`）。

## 已知限制

- 只覆盖 resume/retry 两种确认；设置页的删除/清凭据确认有各自的 `confirmState`，本轮未动。
- 确认仍不持久化（切窗口即失效），这是有意的：重新打开必须重新核对。
- 未在真实崩溃/恢复过程中验证；验证的是内存状态的绑定关系。
