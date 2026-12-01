# R49 七个没人调用的导出函数

## 发现

扫描 `internal/` 下所有导出函数与方法，看它们在**其它文件**里是否被提到（包括测试）：

| 名字 | 文件 | 调用者 |
|---|---|---|
| `view.ErrorLine` | internal/view/view.go | 无 |
| `view.IsFoldable` | internal/view/view.go | 无 |
| `view.PendingLine` | internal/view/view.go | 无 |
| `view.Plural` | internal/view/view.go | 无（注释还写着「a testable helper」——没有任何测试用它） |
| `app.StatusColor` | internal/app/theme.go | 无（实现就是 `return s`） |
| `hermes.LastErr` | internal/adapter/hermes/login.go | 无 |
| `herdrtui.Keys` | internal/adapter/herdrtui/herdrtui.go | 无 |

`internal/` 里的「导出」不是对外 API（模块外无法 import），但它读起来仍然像「有人在用」。
七个里包括一个自称给测试用的辅助函数、一个返回入参的恒等函数，以及一个已经删掉调用方
却留下注释的函数——读者会花时间相信那里有机制。

## 交付

- 删除这 7 个函数，以及因 `PendingLine` 消失而无读取者的 `session.pending` 文案
  （R33 的道门当场要求：1 message key nothing reads）。
- 顺手修掉 `herdrtui` 里 `Keys` 删除后残留的孤儿注释，并把 `setErr` 的注释改成描述
  它真实的用途（冷却期内重新抛出同一个原因）。
- 新门 `internal/d0/deadcode_test.go::TestNoExportedFunctionIsUncalled`：
  - 收集 `internal/` 下所有导出函数与方法；
  - 收集**标识符**层面的使用（AST 里的 `Ident`，注释与字符串不算），按文件计数；
  - 除声明文件外一次都没出现、且声明文件里只有声明那一次 → 判为死代码。

## 判据

| 项 | 结果 |
|---|---|
| 交付树 | 188 个导出函数，全部在别处被提到 |
| 父提交 `410ac81` | 红，且精确列出那 7 个（`parent-red.txt`） |
| 临时加一个没人调用的函数 | 红，点名 `view.StaleLabel`（`probe-red.txt`） |

## 道门自己先被绕过一次（记录）

第一版用「全文词计数」，把定义行与注释也算作提及。于是临时加的探针函数**没有被抓到**——
因为我在它上面写了注释 `// StaleLabel is dead: nothing calls it.`，注释里的名字满足了条件。

改为统计 **AST 里的标识符**（注释与字符串不产生 `Ident`）后，探针立刻被抓到。这条也说明
为什么「文本搜索」类的门容易自欺：它会把描述误当成使用。

## 已知限制

- 只覆盖 `internal/`。`cmd/` 与 `scripts/` 没纳入：前者是入口（一个函数），后者是本机
  开发工具，不是产品代码。
- 只判「有没有被提到」。一个函数被调用但结果是死路径，这道门看不出来。
- 未使用 `-gcflags=-m` 之类的编译器内联信息，也没做跨包类型检查：那是另一类分析。
- `uncalled` 允许名单目前为空；若将来出现只满足接口、名字从不出现在文本中的方法，需要
  在名单里写明理由。
