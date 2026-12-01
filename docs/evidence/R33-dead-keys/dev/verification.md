# R33 消息表只留有人读的 key

## 起点

R27 加的双语键一致性门只比较两张表的键集合，不看有没有人读。这留下两类沉淀：

1. **上一版界面留下的 key**：默认头部在 R10/R13 收拢后，`groups.filter`、`groups.manage`、
   `queue.more`、`session.empty`、`chat.unread`、`conn.error`、`settings.density` 等
   24 条在两张表里各占一行，产品、测试都不再引用（只有两条被测试当作「必须**不**出现」
   的负例引用）。
2. **同一状态的两种措辞**：`error.offline` / `error.unauth` / `error.notFound` / `error.timeout`
   是 `source.unreachable` / `source.auth` / `source.missing` / `source.timeout` 的短形式，
   实际渲染走 `sourceFailure()`，短形式从未被读过。

## 交付

- 删除 21 条无人引用的 key（两张表各 21 行，共 42 行）：`composer.draft`、`groups.all`、
  `groups.ungrouped`、`readingFocus.enter`、`session.pending.one`、`session.empty`、
  `session.emptyHint`、`event.collapse`、`event.copy`、`ask.cancel`、`settings.addSource`、
  `settings.testing`、`settings.density`、`settings.noSources`、`settings.caps`、
  `search.all`、`search.noResults`、`chat.unread`、`chat.unread.one`、`palette.none`、
  `groups.filter`、`groups.manage`、`queue.more`（后三条在门禁第一版跑出来后补删）。
  键数 623 → 601。
- 保留 9 条并写明理由（`error.dismiss`、`error.copy`、`error.offline`、`error.unauth`、
  `error.notFound`、`error.timeout`、`error.hermesDown`、`error.herdrDown`、
  `error.herdrCoreDown`）：它们是同一状态更短/更具体的措辞，包文档承诺「缺键回落到英文
  再回落到键本身」，所以表里的条目属于兜底词汇。
- 新门 `internal/d0/i18n_test.go`：`TestEveryMessageIsReadOrExplained`
  - 读生产源码的全部字符串字面量，识别三种引用形状：`S("k")`、`"k"` 作为数据传递、
    `"prefix." + x` 的家族前缀；再加 `S(key + "Hint")` 这类**拼接后缀**（`suffixes`）。
  - 没被引用的 key 必须在 `allowUnreferenced` 里有非空理由，否则失败并逐条列出。
  - allowlist 本身也要诚实：列了但表里没有 → 红；列了但产品已经读它 → 红并要求删除条目。
  - 「只靠拼接读到」的 key 超过 12 条 → 红，防止后缀通配掩盖整个无关家族。

## 判据

| 项 | 结果 |
|---|---|
| 键数（两表一致） | 601 / 601 |
| 直接读到 | 618（含测试引用） |
| 拼接读到（Hint 家族） | 3 |
| allowlist | 9，每条有理由 |
| 门禁 | PASS |

## 三项对照（都会红）

| 注入 | 输出 | 文件 |
|---|---|---|
| 往两张表加一条没人读的 `orphan.probe` | `1 message key(s) nothing reads and no list explains: orphan.probe` | `orphan-key-red.txt` |
| 让 `error.dismiss` 真的被读 | `allowUnreferenced lists "error.dismiss", but the app reads it now — drop the entry` | `stale-allowlist-red.txt` |

## 过程中我自己犯的错（记录）

第一版门禁只看「以点结尾的前缀」，于是把 `source.authHint` / `source.deniedHint` 判成死键
并删掉——它们其实由 `sourceFailure()` 的 `S(key + "Hint")` 读。`TestErrorState…` 立刻红。
恢复两条文案后，门禁补上「拼接后缀」这一形状，并在注释里写明这次误判。

## 已知限制

- 门禁只解析字符串字面量。用变量拼出来的 key（`S(x)`，x 来自别处）看不见；目前的
  `S(key + "Hint")` 是唯一这种形状，由后缀规则覆盖，并受 12 条上限约束。
- 它判断「有没有人读」，不判断语义是否重复。两条措辞相近的 key 都会被判为有效。
- 未做中文文案的质量审查（那是评审的事）。
