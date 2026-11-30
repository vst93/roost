# R21 证据

本目录记录 composer 焦点环的观测。所有图由 headless `ui.Tester` 渲染真实 `a.View` 得到，不是手绘。

| 文件 | 内容 |
|---|---|
| `composer-dark-unfocused.png` / `composer-light-unfocused.png` | 焦点在别处，编辑器无环 |
| `composer-dark-focused.png` / `composer-light-focused.png` | Tab 进入 composer，环可见 |
| `composer-dark-nextstop.png` / `composer-light-nextstop.png` | 再 Tab 一次离开，环消失 |
| `focused-tests.txt` | `go test ./internal/app -run TestComposerRing -v` 原始输出 |
| `parent-tree-red.txt` | 同一测试在父提交 `be4e666` 上为红 |

环带计数口径：编辑器矩形向四周扩 3 DIP，逐像素比较主题 `Focus` 色（容差 2）。
聚焦 dark/light 各 3652 像素，未聚焦 0；父树上聚焦也是 0。

环的像素分布（dark focused）：y=724 与 725 各 879/887 像素（上边）、y=762/763 各 887/879（下边），
上下两边各两条，即 offset 1 + width 2 的完整一圈。
