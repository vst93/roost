# R31 `internal/app` 数据竞争清零并进 CI

## 起点

`go test ./internal/app -race` 在父提交 `4befbd5` 上报 **135** 处 `WARNING: DATA RACE`。
数量之多让这个包根本无法用竞态检测器做守护，所以「后台回调只在 UI 线程改 App」这条契约
一直只靠评审。

## 根因

`update()` 是唯一把工作交回 UI 线程的入口：

```go
func (a *App) update(fn func()) {
	if a.win != nil {
		a.win.Update(func() { fn() })   // 窗口：由工具包调度到 UI 线程
	} else if a.ctx.Err() == nil {
		fn()                            // 无窗口：在 worker goroutine 上直接执行
	}
}
```

整个视图测试套件都在无窗口的 `ui.Tester` 里跑，于是每个「加载完成 / 发送完成 / 通知到达」
回调都和测试准备读取的状态并发写同一批字段（`loading`、`transcript`、`answers`、`draining`…）。

## 修法

- 无窗口时 `update()` 只把回调**排队**；`View()` 在构帧前 `drainPending()`，
  与窗口的 UI 线程语义一致：所有状态变更都发生在构帧的那个 goroutine 上。
- 测试的轮询辅助改用 `waitTickOf(a)`，每个 tick 先 drain 再 sleep——否则测试会等一件
  没人执行的活。共 26 处 `time.Sleep` 轮询点；带 `*App` 的作用域自动改为 `waitTickOf`。
- 两处测试把它当作「这就是 UI 线程」的调用补了显式 drain：`seedRequest`（客户端通知入口）
  与 `TestAnEventElsewhereMarksItUnread`（`onNotice` 路径）。
- 三处测试顺手暴露了被同步投递掩盖的真实行为，逐一按其意图修正并加了说明：
  - `answerAsk` 成功后清空表单不再依赖客户端把 AskDone 回声同步送回来（有窗口时那是另一个
    UI 回调），`finishAnswer` 自己 `clearAsk`；
  - `TestAnswerFormsLateResults…` 的「延迟 AskDone」改为走 `onNotice`（只动 UI 半边），
    而不是 `client.Apply`（会把请求从客户端也移除，测的就不是同一件事了）；
  - `TestRequestsPreserve…` 的队列改成暂停态：就把「就绪会话上的 armed 队列会被这条通知
    排空」当成断言，测的是排空，不是总览。
- `TestShots` 的三个场景（error / loading / empty-session / no-session）在构帧前 drain 并
  停掉在途加载，否则场景会被迟到的加载覆盖。

## 结果

| 项 | 父提交 | 交付 |
|---|---|---|
| `go test ./internal/app -race` | 135 处 DATA RACE | **0**，268 个测试通过 |
| `go test ./...` | 403 passed | 403 passed / 18 packages |
| `ROOST_SHOTS` 24 张语义+几何门 | 通过 | 通过 |
| `go test ./internal/d0` / `./internal/i18n` | 9 / 3 通过 | 9 / 3 通过 |

## 有牙

把 `update()` 退回原行为（`-overlay` 挂载）后，三个具有代表性的测试立刻回到 `DATA RACE`：
`TestQueueStatesAreDistinct`、`TestChoosingASessionOpensItsTranscript`（`race-red.txt`）。

## CI

`ci.yml` 的 `test` job 增加一步（仅 Linux，避免另外两个 runner 为了 CGO race runtime 白装东西）：

```yaml
- name: Race detector on the view package
  if: runner.os == 'Linux'
  run: go test -race -count=1 ./internal/app
```

## 已知限制

- 只覆盖 `internal/app`。`internal/client` 与适配器的并发由各自的 `-race` 用例覆盖，
  未加进 CI（网络等待多，耗时更长）。
- 无窗口时 `refresh()` 仍什么都不做；需要「立刻生效」的测试必须自己 drain。这是有意的：
  在窗口里 `refresh` 只是请求下一帧，不是同步执行。
- 未在真实窗口 + `-race` 下跑（需要 Xvfb + 真实 event loop）；本轮验证的是测试路径，
  它现在与窗口路径共用同一套「只在 UI 线程改状态」的模型。
