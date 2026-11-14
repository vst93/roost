# M0-H · Hermes 只读适配器（实现记录）

> 日期：2026-11-14 · 范围：`state.db` 只读 → sessions / transcript / search
> 依据：`docs/HERMES.md` §3 布局、§4 验收 · `docs/PLAN.md` §5 布局
> 本文件是**实现轮**记录：每条结论后面都跟着真实命令与真实输出。
> 未提交任何 commit（工作树故意留脏）。

---

## 0. 硬约束逐条对照

| 约束 | 落实情况 |
|---|---|
| 不许 `git commit` / `git push` | 未执行。`git status --porcelain` → `?? cmd/ ?? go.mod ?? go.sum ?? internal/`，HEAD 仍是 `3197264 docs: Hermes integration plan` |
| `state.db` 只读打开 | 连接 DSN 为 `file:///home/tar/.hermes/state.db?mode=ro&_pragma=query_only(1)`，Open 后校验 `PRAGMA query_only == 1`，不等于 1 直接拒绝打开（`internal/agent/hermes/db.go`） |
| 不全盘扫描 | 只读了 `~/workspace/roost`（源码）与 `~/.hermes/state.db`。所有 SQL 都是点查/带 `LIMIT`，没有 `find /`、没有 `grep -r /` |
| 不启动 GUI / 不截图 / 不长连接 | 全程 CLI + 短连接；每次命令打开-查询-关闭 |
| `CGO_ENABLED=0` 必须编过 | SQLite 驱动 = `modernc.org/sqlite v1.62.0`（纯 Go）。见 §4 验收第 2 行（`CGO_ENABLED=0 go test ./...` 也过了） |
| 不问问题，取最小实现 + 写明怎么判断对错/回退 | 见 §6「怎么判断对错 / 怎么回退」 |
| 拉包不加全局代理 | `http_proxy=… https_proxy=… go mod tidy`（单命令前缀），没有 `export` |

---

## 1. 交付物

```
go.mod                                   module github.com/vst93/roost, go 1.26.0
go.sum
cmd/roostd/main.go                       sessions | transcript | search（含 --agent/--json/--db）
internal/proto/proto.go                  Session / Event / SearchHit / Status / EventType（单一真源）
internal/agent/agent.go                  Adapter 接口 + Cap 位集 + ListOptions/Options/Cursor
internal/agent/hermes/db.go              只读打开 + schema 能力探测 + DSN/pragma/错误类型
internal/agent/hermes/discover.go        List（source 过滤 / archived·hidden 排除 / 排序 / status）
internal/agent/hermes/transcript.go      Transcript（增量游标 = messages.id，行 → 事件映射）
internal/agent/hermes/search.go          Search（messages_fts 优先，LIKE 兜底）
internal/agent/hermes/hermes_test.go     临时 SQLite 最小同构 schema 的 9 个测试
```

`internal/proto` 是唯一真源：adapter 只往 `proto.Session` / `proto.Event` / `proto.SearchHit` 上映射，
`cmd/roostd` 只做 JSON 编码。写侧方法（Send/Interrupt/Approve/Kill/Rename/New）**故意没有**放进
`agent.Adapter`——本轮实现不了的能力不出现在接口上（也就不会假声明）。

---

## 2. 实测到的 schema 细节（不是照抄文档）

查询一律用 `sqlite3 'file:/home/tar/.hermes/state.db?mode=ro' "…"`。

### 2.1 两表实际列（`.schema`）

`sessions`（本机 3058 行）：文档里列的关键字段全部存在，且**多出** `display_name` / `pinned` /
`runtime_revision` / `transcript_revision` / `last_read_at` / `created_source` / `auto_archived` 等。
有用的索引现成：
`idx_sessions_effective_activity ON (COALESCE(last_activity_at, started_at) DESC, started_at DESC)`
—— 正好就是规格要求的排序键，直接复用。

`messages`（本机 103k+ 行）：`id INTEGER PRIMARY KEY AUTOINCREMENT`（增量游标来源）、
`role / content / tool_calls / tool_name / reasoning / display_order / timestamp(REAL) /
active / compacted / display_kind / display_metadata`。索引
`idx_messages_session_id(session_id, id)` 让「按 id 增量」是索引扫描。

`timestamp` / `started_at` / `last_activity_at` 都是 **REAL unix 秒**，带亚秒小数：
`started_at=1794627109.0505908`、`last_activity_at=1794630458.6231561`。转 RFC3339 时保留纳秒。

### 2.2 `role` × `display_kind` 真实分布

```sql
SELECT role, coalesce(display_kind,'<null>'), count(*) FROM messages GROUP BY 1,2 ORDER BY 3 DESC;
```
```
assistant|<null>                49195
tool|<null>                     46142
user|<null>                      5575
user|internal_notification       2000
assistant|hidden                  322
session_meta|<null>               133
user|steer                         67
assistant|failed_turn              18
user|process_complete               5
```
→ `display_kind` 只出现在少数行，**不足以作为事件类型的主依据**；主依据是 `role` + 各 payload 列。

### 2.3 `active` × `compacted` 真实分布

```sql
SELECT active, compacted, count(*) FROM messages GROUP BY 1,2;
```
```
0|0|21882     ← 被取代 / 非活跃
0|1|34958     ← 压缩痕迹
1|0|46617     ← 渲染用的活动行
```
注意 `active=0 AND compacted=0` 有 21882 行：所以过滤条件是 **`active=1 AND compacted=0`**
（不是只过滤 `compacted=1`）。数据不删，只是不渲染。

### 2.4 `sessions.source` 分布（决定默认过滤）

```sql
SELECT source, count(*), sum(archived), sum(hidden) FROM sessions GROUP BY 1 ORDER BY 2 DESC;
```
```
cron     2709 | 0 | 0
feishu    173 | 0 | 0
subagent  155 | 0 | 0
tui        12 | 0 | 0
gui         8 | 0 | 1     ← 唯一一条 hidden
cli         2 | 0 | 0
```
默认前台 = `{feishu, gui, tui, cli}`（194 条），`--include-background` 时才带 `cron`/`subagent`（3058 条）。
`archived=1` 本机 0 条，`hidden=1` 1 条——排除逻辑靠单测覆盖（见 §5）。

### 2.5 `content` / `tool_calls` 的真实形态（渲染映射的依据）

样本会话 `20261114_113149_a461d0ce`（feishu），按 `display_order,id`：

```
id     role       content                                     tool_name    tool_calls                       reasoning
345044 user       "我想做一个跨平台的 agent 和 herdr 管理工具…"  (null)       (null)                           (null)
345045 assistant  ""                                          (null)       [{"id":"call_00_…","type":"func…  "Let me understand the request…"
345046 tool       <untrusted_tool_result source="web_search"> web_search   (null)                           (null)
345052 tool       {"output": "hc MISSING\nherdr /home/tar…    terminal     (null)                           (null)
```

结论（这就是映射规则的全部依据）：

- `role=user` → `content` 是**纯文本**（`content LIKE '[{%'` 命中 0 行，没有多模态 JSON 数组）。
- `role=tool` → `tool_name` 有值，`content` 是工具结果原文（有的是裸文本，有的是 `{"output":…}`）。
- `role=session_meta` → **133 行全部字段为空**（连 `content` 都是空串），它是一个边界标记。
- `role=assistant` 的三种载荷：
  - `content` 非空 = 正文；
  - `tool_calls` 非空 = **JSON 数组**，`[{"id","call_id","response_item_id","type":"function","function":{"name","arguments"}}]`，
    `arguments` 是**字符串形式的 JSON**；
  - `reasoning` 非空 = CoT 文本。

该会话的 assistant 组合分布：

```sql
SELECT role,
 case when content is null or content='' then 'no_content' else 'content' end,
 case when tool_calls is null or tool_calls='' then 'no_tc' else 'tc' end,
 case when reasoning is null or reasoning='' then 'no_reason' else 'reason' end, count(*)
 FROM messages WHERE session_id='20261114_113149_a461d0ce' AND role='assistant' GROUP BY 1,2,3,4;
```
```
assistant|content|no_tc|no_reason   4
assistant|content|no_tc|reason      2
assistant|content|tc|reason         1     ← 同时有正文和工具调用
assistant|no_content|no_tc|no_reason 1
assistant|no_content|tc|no_reason   5
assistant|no_content|tc|reason     54     ← 最常见：思考 + 工具调用
```

`tool_calls` 数组长度分布（全库）：`1→38635, 2→3164, 3→336, 4→51, 5→5, 6→3, 7→2, 9→1`
——**多数是 1 个调用，但确实存在并行多调用**。

**行 → 事件映射（每条 messages 行 = 恰好 1 个事件）**：

| role | 事件 type | text | tool_name |
|---|---|---|---|
| `user` | `user_message` | `content` | — |
| `tool` | `tool_result` | `content` | `tool_name` |
| `session_meta` | `session_meta` | `content`（通常空） | — |
| `assistant` 有正文 | `assistant_text` | `content` | — |
| `assistant` 无正文有 `tool_calls` | `tool_call` | 单调用 = `function.arguments`；多调用 = 原始 `tool_calls` JSON | `function.name` 去重后逗号连接 |
| `assistant` 只有 `reasoning` | `thinking` | `reasoning` | — |
| 其它 role | 不渲染（游标仍前进） | | |

优先级：**正文 > 工具调用 > 推理**。理由见 §6「已知取舍」——这是为了满足验收
「transcript 事件数 ≤ DB 行数」而定的；代价是「同时有 reasoning 和 tool_calls」的行
（本会话 54 行）只显示工具调用、丢掉 reasoning。

### 2.6 `messages_fts` 结构与可用性（实测可 join）

```sql
.schema messages_fts
CREATE VIRTUAL TABLE messages_fts USING fts5(content, tool_name, tool_calls,
    content='messages_fts_src', content_rowid='id')
```
- **external content** 表，`content_rowid='id'` → `messages_fts.rowid` 就是 `messages.id`，join 成立。
- 配套视图 `messages_fts_src` 把 `role='tool'` 的 content 截到 8192 字节。
- 索引写入由触发器维护，触发器里**显式排除 `source='cron'` 和 `role='tool'`**（tool 行不进索引）。
- 另有 `messages_fts_trigram`（tokenize=trigram），本轮未用。
- 实测：`SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'herdr'` → 188；
  加 `m.active=1` → 166。查询 0.017s。

一个**踩到的坑**：FTS 同时索引了 `tool_calls` 列，所以会命中「`content` 为空、匹配发生在 `tool_calls` 里」
的 assistant 行，此时 `snippet(…, 0, …)`（content 列）返回空。修法（已实现）：

```sql
COALESCE(NULLIF(snippet(messages_fts,0,'','','…',12),''),
         NULLIF(snippet(messages_fts,2,'','','…',12),''),   -- tool_calls
         NULLIF(snippet(messages_fts,1,'','','…',12),''),   -- tool_name
         '')
```

`state_meta` 里**没有** `schema_version`（HERMES.md 曾假设有）：实际只有
`db_file_generation` 和 `fts_storage_version=3`（外加海量 `gateway.admission.result.v1.*`）。
所以能力探测改为**按表/列的存在性**做（见 §3），`PRAGMA user_version=0`、`application_id=95724417`，都不可靠。

---

## 3. 行为规格 → 实现对照

### `sessions`
```sql
SELECT s.id, s.source, COALESCE(s.title,''), COALESCE(s.cwd,''), COALESCE(s.profile_name,''),
       COALESCE(s.message_count,0), COALESCE(s.tool_call_count,0),
       s.last_activity_at, s.started_at, COALESCE(s.estimated_cost_usd,0),
       COALESCE(s.git_branch,''),
       (SELECT m.role FROM messages m
         WHERE m.session_id=s.id AND m.active=1 AND m.compacted=0
         ORDER BY m.id DESC LIMIT 1) AS last_role
FROM sessions s
WHERE s.archived=0 AND s.hidden=0 AND s.source IN ('feishu','gui','tui','cli')
ORDER BY COALESCE(s.last_activity_at, s.started_at) DESC, s.started_at DESC
```
- JSON 键 = `id agent title source cwd profile message_count tool_call_count updated_at status cost_usd git_branch`（实测输出键序一致）。
- `updated_at` 取 `last_activity_at`，为空时是 `null`（本机 194 条里 27 条为 null）。
- `--limit N` 追加 `LIMIT ?`；默认不限（否则 `--include-background` 的「明显更多」无法成立，
  因为 front 就有 194 条）。
- `status` 推导（保守，不猜 `done`）：
  - 最后一条活动消息 `role=user` 且 `updated_at` 在 5 分钟内 → `working`
  - 最后一条是 `assistant` → `done`（那一轮结束了）
  - 其余（无消息 / tool 结尾 / user 但已过期）→ `unknown`
  - 本机实测分布：`done 126 / unknown 68`（无 `idle/blocked/working`，符合「没有 herdr 集成就别瞎猜」）

### `transcript`
```sql
SELECT id, role, content, tool_calls, tool_name, reasoning, display_order, timestamp
FROM messages
WHERE session_id=? AND active=1 AND compacted=0 AND id>?
ORDER BY CASE WHEN display_order IS NULL THEN id ELSE display_order END ASC, id ASC
LIMIT ?
```
- 事件键 = `id role type text tool_name timestamp`；`type ∈ user_message|assistant_text|thinking|tool_call|tool_result|session_meta`。
- 排序 `display_order` 再 `id`；`display_order` 可空（`session_meta` 就是 `NULL`），空值退化为 `id`。
- 游标 = `messages.id`，`--since-id N` → `id > N`；返回的 next cursor 是**见过的最大 id**（含被过滤掉的行），
  所以不会因为过滤而反复重读。
- 未知 session id → 明确错误 `hermes: unknown session "…"`，不是空数组。

### `search`
- 优先 `messages_fts`（见 §2.6）；`--q` 不是合法 FTS5 语法时（如 `AND OR (`）或没有 FTS 表时，
  退化到 `instr()` 字面扫描（`LIKE` 的等价物，但不用转义 `%`/`_`），并在同一次 SQL 里也匹配 `tool_calls`。
- 实测：FTS 路径 `--q herdr` → 50 条（limit），0.1s；LIKE 兜底全表 `instr` 扫描约 0.9s。
- 结果 `{session_id message_id role snippet timestamp}`，按 `messages.id DESC`。

---

## 4. 验收（逐条真实命令 + 真实输出）

```
$ gofmt -l .
(无输出)

$ go build ./...
exit 0

$ CGO_ENABLED=0 go build ./...
exit 0

$ go vet ./...
(无输出)

$ go test ./...
?   	github.com/vst93/roost/cmd/roostd	[no test files]
?   	github.com/vst93/roost/internal/agent	[no test files]
ok  	github.com/vst93/roost/internal/agent/hermes	0.279s
?   	github.com/vst93/roost/internal/proto	[no test files]

$ CGO_ENABLED=0 go test ./...
ok  	github.com/vst93/roost/internal/agent/hermes	0.279s
```

| # | 命令 | 预期 | 实测 | 结果 |
|---|---|---|---|---|
| 1 | `go build ./...` | 0 | exit 0 | ✅ |
| 2 | `CGO_ENABLED=0 go build ./...` | 0（纯 Go） | exit 0（`modernc.org/sqlite`） | ✅ |
| 3 | `go vet ./...` | 无输出 | 无输出 | ✅ |
| 4 | `go test ./...` | 全绿 | `ok github.com/vst93/roost/internal/agent/hermes` | ✅ |
| 5 | `roostd sessions --agent hermes --json` | ≥1，首项 source ∈ {feishu,gui,tui,cli} | `len = 194`，`first = 20261113_003832_dc0211 gui` | ✅ |
| 6 | `… --include-background`（打印 len） | 明显更多 | `len = 194` → `len = 3058` | ✅ |
| 7 | `… transcript --id 20261114_113149_a461d0ce --json`（len/首项 type/role） | >0 且 ≤ DB 行数 | `len = 177`，`first = user_message user`；同刻 DB `SELECT count(*) … active=1 AND compacted=0` = **177** | ✅ |
| 8 | `… search --q herdr --json`（打印 len） | ≥1 | `len = 50`（limit 50；FTS 全量命中 166） | ✅ |
| 9 | 只读证明 | mtime 不变 + `curl /api/status` 正常 | 见下 | ✅ |

第 5/6/7/8 条的原始输出：

```
$ /tmp/roostd sessions --agent hermes --json --db ~/.hermes/state.db | python3 -c "…"
len = 194
first = 20261113_003832_dc0211 gui | done

$ /tmp/roostd sessions --agent hermes --json --include-background --db ~/.hermes/state.db | python3 -c "…"
len = 3058
sources = ['cli','cron','feishu','gui','subagent','tui']      # 默认时 = ['cli','feishu','gui','tui']

$ /tmp/roostd transcript --agent hermes --id 20261114_113149_a461d0ce --json --db ~/.hermes/state.db | python3 -c "…"
len = 177
first = user_message user
first keys = ['id','role','text','timestamp','tool_name','type']
Counter({'tool_result': 100, 'tool_call': 59, 'assistant_text': 9, 'user_message': 8, 'session_meta': 1})

$ /tmp/roostd search --agent hermes --q herdr --json --db ~/.hermes/state.db | python3 -c "…"
len = 50
first = {'session_id': '20261114_113149_a461d0ce', 'message_id': 345332, 'role': 'assistant'}
```

`sessions --json --limit 2` 的完整样本（验证键名与 RFC3339）：

```json
[{"id":"20261113_003832_dc0211","agent":"hermes","title":"BiliFM 发布正式版并删除预览版","source":"gui",
  "cwd":"/home/tar","profile":"default","message_count":426,"tool_call_count":208,
  "updated_at":"2026-11-14T04:35:42.04624176Z","status":"done","cost_usd":0,"git_branch":""},
 {"id":"20261114_103903_f8c903","agent":"hermes","title":"审查记忆、技能与配置冲突","source":"gui",
  "cwd":"/home/tar","profile":"default","message_count":221,"tool_call_count":112,
  "updated_at":"2026-11-14T04:28:58.545933485Z","status":"done","cost_usd":0,"git_branch":""}]
```

排序与 SQL 完全一致（用 DB 自己算一遍对比）：

```
$ sqlite3 'file:…?mode=ro' "SELECT id FROM sessions WHERE archived=0 AND hidden=0
    AND source IN ('feishu','gui','tui','cli')
    ORDER BY COALESCE(last_activity_at, started_at) DESC, started_at DESC;" > /tmp/sql_order.txt
$ diff /tmp/sql_order.txt <(roostd 输出的 id 顺序)
ORDER MATCHES SQL (coalesce desc)
```

增量游标在真实库上跑通（`since-id = 345334`，返回 4 条）：

```
$ roostd transcript --agent hermes --id 20261114_113149_a461d0ce --since-id 345334 --json
len 4
[(345335,'tool_result'), (345336,'tool_call'), (345340,'tool_result'), (345341,'assistant_text')]
```

非法 FTS 语法不炸（退化到字面匹配）：

```
$ roostd search --agent hermes --q "AND OR (" --json
len 0
```

### 第 9 条 · 只读证明

```
$ stat -c '%y %s' ~/.hermes/state.db
2026-11-14 12:37:05.785944500 +0800 1258340352
$ roostd sessions … && roostd transcript … && roostd search …
$ stat -c '%y %s' ~/.hermes/state.db
2026-11-14 12:37:05.785944500 +0800 1258340352      ← 完全一致

$ curl -s http://127.0.0.1:9119/api/status
{"version":"0.23.1", …, "gateway_running":true, "gateway_state":"running", … ,"overall":"ok"}
```
注意 `state.db-wal` 在同一分钟有写入 —— 那是 **Hermes gateway 自己**在写（本会话正在跑）；
我们的只读连接既没碰主库也没碰 WAL。单测 `TestReadOnly` 另外直接在 adapter 连接上试着
`INSERT` / `DELETE`，两者都报错。

---

## 5. 测试覆盖（`internal/agent/hermes/hermes_test.go`）

建库方式：`t.TempDir()` 里用 `modernc.org/sqlite` 建**最小同构 schema**
（只有 `sessions` / `messages` 两张表 + 我们用到的列，330 张其余表一律没有），
不读、不依赖本机 `state.db`。

| 测试 | 覆盖点 |
|---|---|
| `TestListSourceFilter` | ① source 过滤（默认只出 feishu/gui）② `archived=1`/`hidden=1` 排除；含排序、limit、字段映射、`updated_at` |
| `TestTranscriptSkipsCompacted` | ③ `compacted=1`/`active=0` 跳过（且不删数据，游标仍到 6）；④ `since-id` 增量游标 + 回放为空；`--limit` 生效 |
| `TestRenderMessage` | 行→事件映射：assistant 正文/工具调用/推理三选一、多调用逗号连接、未知 role 不渲染 |
| `TestTranscriptUnknownSession` | 未知 id 返回明确错误 |
| `TestSearchFallback` | 无 FTS 表时 LIKE 兜底；FTS 非法查询不报错；空查询 |
| `TestUnknownSchema` | ⑤ 非 SQLite 文件 / 缺表 / 缺列（`ALTER TABLE messages DROP COLUMN active`）/ 文件不存在 → **`*UnsupportedSchemaError`，不 panic**；错误信息里点名缺的列 |
| `TestReadOnly` | `INSERT` / `DELETE` 在 adapter 连接上必须失败 |
| `TestCapabilities` / `TestDeriveStatus` | 能力位集与状态推导 |

```
$ go test ./internal/agent/hermes/ -v 2>&1 | grep -E '^(=== RUN|--- (PASS|FAIL)|PASS|FAIL|ok)'
=== RUN   TestListSourceFilter
--- PASS: TestListSourceFilter
=== RUN   TestTranscriptSkipsCompacted
--- PASS: TestTranscriptSkipsCompacted
=== RUN   TestTranscriptUnknownSession
--- PASS: TestTranscriptUnknownSession
=== RUN   TestSearchFallback
--- PASS: TestSearchFallback
=== RUN   TestUnknownSchema
--- PASS: TestUnknownSchema
=== RUN   TestRenderMessage
--- PASS: TestRenderMessage
=== RUN   TestReadOnly
--- PASS: TestReadOnly
=== RUN   TestCapabilities
--- PASS: TestCapabilities
=== RUN   TestDeriveStatus
--- PASS: TestDeriveStatus
ok  	github.com/vst93/roost/internal/agent/hermes
```

---

## 6. 怎么判断对错 / 怎么回退

**判断对错（可复现）**

1. 构建议报告 §4 跑一遍；`sessions` 的 id 顺序必须与 §4 那条 `diff` 的 SQL 完全一致（我没用任何自定义排序）。
2. `transcript` 的 `len` 必须等于同一条 SQL 的计数：
   `SELECT count(*) FROM messages WHERE session_id=? AND active=1 AND compacted=0`。
   本会话实测两边都是 177；DB 是活的，这个数会随 Hermes 继续写而变，**两个数相等才是判据**，不是固定值。
3. `search` 与 SQL 对比：`SELECT count(*) FROM messages_fts f JOIN messages m ON m.id=f.rowid
   WHERE messages_fts MATCH 'herdr' AND m.active=1` → 166（≥ limit 50）。
4. 只读：跑完 `stat -c '%y' ~/.hermes/state.db` 必须不变；`curl 127.0.0.1:9119/api/status` 必须
   `overall":"ok"`；单测 `TestReadOnly` 必须过。
5. 不认识 schema 的判据：单测 `TestUnknownSchema` 必须返回 `*UnsupportedSchemaError`
   且信息里含缺失项名称——绝不静默返回空。

**回退**

- 单元回退：删掉 `cmd/roostd/` 与 `internal/` 即可；`go.mod` 只多一个 `modernc.org/sqlite` 依赖，
  没有任何迁移/写操作，Hermes 那边**零副作用**（没装插件、没改配置、没动 DB）。
- 行为回退：`--db` 指到别的副本即可；schema 一变（新 Hermes），`Open` 会直接抛
  `UnsupportedSchemaError` 而不是给出错误结果——上层按 HERMES.md 的降级策略切到 C 面（HTTP）。
- 风险较高的一处是 `status` 启发式（5 分钟窗口 + 最后一条 role）。它只影响显示，不影响数据；
  不信任时把 `deriveStatus` 改成恒返回 `unknown` 就退化成最保守的行为。

**已知取舍（明说，不藏）**

1. 一条 messages 行 → 恰好一个事件。因此 `reasoning` 在「同时有 tool_calls」的行（本会话 54 行）
   被丢弃，只是为了满足验收里「事件数 ≤ DB 行数」。下一轮若客户端要展示 CoT，可加 `--expand`
   让单行展开为 `thinking` + `tool_call` 多事件（游标语义不变，仍用最大 id）。
2. 多工具调用行（全库 3164+ 行）折叠成一个 `tool_call` 事件，`tool_name` 用逗号连接，
   `text` 保留原始 `tool_calls` JSON —— 信息不丢，但渲染成一条。
3. `search` 只搜 `content`/`tool_name`/`tool_calls`（FTS 索引本身的名单），**没有 source 过滤**，
   所以会命中 cron 会话；规格没要求，先用最小实现，下一轮可加 `--include-background` 同款开关。
4. `sessions` 默认只列 `{feishu,gui,tui,cli}`，`local` 等未来 source 会被同时排除在默认和
   `--include-background` 的口径外（`--include-background` 目前= 不设 source 条件，所以其实会带上）。
5. `Capabilities()` 只声明 `list,read,usage[,search]`；`send/approve/kill/...` 未实现也**未声明**。

---

## 7. 下一轮（M1-H 预备）

- `internal/agent/hermes/chat.go`：`hermes chat -q … --format stream-json --resume <id>`（HERMES.md §1.3），
  与 `codex exec --json` 同范式；那时 `CapSend/CapResume/CapNew` 才进接口。
- `state.go`：`herdr integration install hermes` 落地后，用 herdr 的 `agent list` 覆盖当前
  `last_activity_at` 启发式（把 `unknown/done` 换成真实五态）。
- `stream.go`：`/api/sessions/{id}/chat/stream` + `/api/events`（HERMES.md 待验 1/4：SPA 未构建时
  token 拿不到，先用固定 `HERMES_DASHBOARD_SESSION_TOKEN`）。
