# R32 「停止」只能发一次

## 缺陷

停止按钮由运行时的 working 状态驱动，而那个状态要等中断落地才变。fixture 在微秒级回答，
所以测试里看不到这个窗口；真实运行时是秒级，在这段时间里按钮**还在、还能按**。第二次
Ctrl+C 就落在 pane 已经开始收尾之后。

队列为同类问题准备了标记（「已发出、结果未知」），停止没有——它的结果不是一次投递。
所以它需要自己的守卫。

探测（交付前）：用 `w.Stream = true` 的 fake，点击后立即变 `turnRunning=false`、按钮消失，
**看不到缺陷**；把 fake 换成阻塞到测试放行的 `stopCounter` 后，连按三次 → 运行时被要求
停止 3 次。

## 交付

- `App.interrupting map[core.SessionKey]bool`：调用前标记、结果回来（成功或失败）清除。
  失败可重试（什么都没送达），在途不可重复。
- `stopTurn` 在标记存在时直接返回——这是修复本身；按钮文案是提示。
- 按钮在途时显示 `composer.stopping`（「Stopping…」/「正在停止…」）并禁用：一个仍写着
  「Stop」的禁用按钮只会让人再按一次，然后以为没反应。
- 新增 2 条 i18n key（中英各一）。

## 判据

| 门 | 结果 |
|---|---|
| G0 `TestStopIsSentOnce` | 一次点击后按钮改为 `composer.stopping`；再按两次，运行时只被要求 1 次 |
| G1 `TestStopClearsItsMarkAndAllowsRetry` | 结果回来后标记清除，新的、明确的停止允许再发（计数 2） |
| G2 `TestStopMarkIsPerSession` | 标记不串到别的会话 |
| 基础门禁 | build/vet 0；`go test ./...` 406 passed / 18 packages；`-race` 271 passed / 0 竞争；ROOST_SHOTS 24 张；i18n 3 项；d0 9 项 |

## 有牙

删掉 `stopTurn` 的重复守卫后 G0 立刻红：`the runtime was asked to stop 3 time(s), want 1`
（`mutation-red.txt`）。

## 已知限制

- 标记只在内存：进程退出后丢失。停止请求本身不是投递，没有持久化语义，也没有「重启后
  是否已停」的判断——那时用户重新看状态即可。
- 运行时若接受了请求但从不改状态，按钮会一直显示「Stopping…」直到标记被清除（本轮在
  成功/失败两条路径都清除）；没有超时兜底，因为 20 秒的调用超时已经会走到失败分支。
- 只在 fake 的阻塞夹具上验证，未对真实 herdr/Hermes 的停止延迟实测。
