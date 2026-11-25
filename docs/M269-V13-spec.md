# 本轮 spec（≤4KB）

主线：P0（R1–R5）已由 M268-R8 闭合，恢复 UI 打磨排队项。本轮 = V3 前的一处具体偏离。

## 缺陷（可量）
`docs/DESIGN.md` §3：transcript 内容列 `max-width 760` 居中（M248-U14/M249-U15 已在会话页落地）。
设置页的表单**没有任何列宽**：`app/views/settings.asuka` 的 `component Group` 根 `Column` 是 `width: 100%`，
外层 `Scroll` 只有 `padding: theme.space24`。1280 宽窗口里表单宽 = 1280-48 = **1232 点**，
每一条说明句（`lines: 3`）与每个输入框都跑满 1232 点——和 M259-V11 修掉「空态横贯整个窗格」是同一个形状，
只是这次在设置页。

## 改法（一处）
`Group` 的根 `Column` 加 `maxWidth: theme.columnWidth` + `alignSelf: .center`。
三组同宽同左沿；窄于 760 时 `100%` 赢、居中成恒等（与 transcript 同一条规则，不需要第二个断点）。
页头（标题 + Done）与 Save 行留在窗格边缘——M252-U18 已经定下「工具栏在边缘、读的东西在栏里」。

## 验收
1. 源码门禁 `internal/ui/settings_column_test.go`：Group 根块必须同时有 token 的 maxWidth 与 alignSelf: .center、
   不许写字面宽度、Field/Group 的 `width: 100%` 仍在（窄窗不塌）+ 变体夹具。
2. 真窗口：`scripts/smoke/desktop-settings-column.py`（真 Xvfb/openbox/GTK + 真 roostd），
   量设置表单里最长的一行墨宽；before = 父提交同命令构建；同二进制控制组。
3. `go build ./... && go vet ./... && go test -count=1 ./...`；`asuka check app`；`asuka test app`。
