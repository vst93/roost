# roost · 产品定位

2026-11-17 用户定稿。本文件优先于 README / PLAN 中的早期架构草案。
R1 已定稿定位；以下 §1–§3 是持续有效的产品边界，实施与验收状态另见文末。
2026-11-21 用户拍板：§1 增补**迭代体验轴**（方向固定）、**桌面优先**与**样式锚点**，§2–§3 的边界一字未动。

## 1. 一句话

**roost = Alma 那样的桌面客户端，但默认接 Hermes，并且照旧双接 herdr（TUI + core）。**
只做「看 + 回」，**不托管任何 agent**；桌面、Web、移动端沿用同一定位。

对标 [Alma](https://alma.now)（herdr 的 GUI client）：把 agent 的 transcript 渲成 chat，
按 Needs you / Working / Done 分组，随时切回真实终端，多机可用。

**迭代轴固定在这条体验轴（2026-11-21 用户拍板）：谁需要你优先 → 打开聊天 → 一键回答 →
随时切回真实终端。** 待响应项（审批 / clarify / 未回答）自动升顶并给通知；transcript 渲成
干净聊天而不是终端回滚；审批与 clarify 的选项变按钮、一键回答；随时切回真实终端（herdr pane）。
已建成的连接闭环（Hermes 连接、审批与 clarify 与 Stop、herdr 双接入、Web 与移动、设置与连接引导）
是这条轴的**底座**，只修 bug、不再新开线；选题不再以连接闭环表为主轴。
体验轴第四条「随时切回真实终端」**实现定为 A**：复用 herdr 双接入已有的原语（pane 读屏 + `send-keys`）
包一层终端视图，不接 pty（B 已否决）——与 Alma 同源，且不越过 D0。

**桌面优先（2026-11-21 用户拍板）：这条体验轴全部在桌面端构建与验收。**
Web 与 Android 降为维护态，只修 bug、不新开线（移动命中区、移动布局、手机推送一并暂缓）；
桌面是唯一的主战场，判据都取真桌面窗口上的证据。

**样式锚点（2026-11-21 一并固定）：** 样式固定在**可读性**——transcript 聊天干净可读、回答面
一目了然；液态玻璃只是质感层（窗格 / 卡片 / 按钮），不是迭代目标本身，不再单开纯质感轮。
图标固定 **IconPark**（iconpark.oceanengine.com，Apache-2.0，24 点线性、纯 `currentColor`，
一色不染因此一套图标在三个主题里都成立），先落桌面端 UI 面。

## 2. 三条边界

1. **默认 Agent = Hermes**。完整交互面（发消息 / 审批 / clarify / 中断 / 事件订阅 /
   远端 Token 与账号密码双认证）建在 Hermes 官方 REST + JSON-RPC WS 服务接口上。
   服务由用户独立运行，roost 负责连接；CLI 直连与 `roostd serve` 未指定 `--agent` 时默认接 Hermes，
   带 `--hub` 的命令未指定 `--agent` 时沿用该 hub 的主 agent。
2. **herdr 照旧双接入**。Herdr TUI socket 与 herdr-core（OpenRPC）是两个独立运行时，
   两个都接。pane 里的 agent **可看可回**，经 herdr 自己的 `agent.prompt` / `send-keys`
   遥控已有运行时；必须由用户显式选择目标 pane，并硬校验 workspace。
3. **不自己代理、不接管 agent 进程**。删除 roost 自己拉起 `codex exec` 的整条路径。
   其他 agent（codex / claude / pi）的直接接入只做**只读历史渲染**；要回复这些 agent，
   就经 herdr 写到 pane 里正在运行的那个。保留 Codex 的 `List` / `Read` / `Expand`，
   不再提供直接 `Send` / `Resume` / `New`。Pi、Codex 与 Claude Code 的历史记录可通过「继续对话」交给正在运行的本地 herdr 恢复。

CLI 的默认选择规则如下，显式选择始终决定实际目标：

| 使用方式 | 未指定 `--agent` | 显式选择 |
|---|---|---|
| 直连命令（未传 `--hub`） | Hermes | `--agent NAME` 选择本机适配器 |
| `roostd serve` | 只挂载 Hermes，并以其为主 agent | 重复或逗号分隔的 `--agent` 中，第一个为主 agent |
| 带 `--hub URL` 的命令 | 该 hub 的主 agent，可以是 Codex 等只读连接 | `--agent NAME` 选择该 hub 已挂载的连接 |

例如，hub 以 `serve --agent codex --agent hermes` 启动时，`sessions --hub URL` 读取 Codex；
`sessions --hub URL --agent hermes` 才选择该 hub 的 Hermes。主 agent 为只读连接时，
发送仍按其能力拒绝，不会自动改发 Hermes。选择规则的源码与复跑证据见 [R12](legacy/M118-R12.md)。

## 3. D0 的结构性判据

D0「观察与遥控层，不是宿主」必须有可验证的形式：

> **roost 的进程树里不应该出现任何 agent 二进制。**

R2 在 `internal/d0/` 落地源码与 Linux 真实进程树两层检查：源码不存在启动 agent
二进制的 exec 调用，roost 的真实进程树中也没有 agent 二进制。只读历史和通过 Hermes /
herdr 官方接口遥控已有运行时符合这一边界。

[D0 无感原则](PRINCIPLES.md) 的硬线继续有效：不改 agent / herdr 配置、不读 agent 数据库、
jsonl 只读且不改 mtime、不注入代理、不替换二进制、不常驻自启；`roostd serve` 由用户显式启动。
该原则文档已同步撤销只读数据库、agent 启动参数与过时待修方案，
明确用户选择 pane / workspace 校验和通道可写性；早期允许启动 agent 子进程的描述不再适用。

[PLAN 的架构与适配器边界](legacy/PLAN.md#2-架构决策)已同步撤销强制 hub、app 自动拉起、
headless agent 子进程与能力缺失自动转发 pane 的旧方案。历史调研里的上游命令、
早期里程碑和交付记录不构成恢复这些路径的授权；版本探测也不能例外启动 agent 二进制。

## 已完成轮次与接续边界

任务书中的「下一轮 R1」已有以下交付；重复收到任务书时，先核对这些提交与当前文件，
从未完成项接续，不重新创建定位文档、删除已删除的代码或重做已完成的能力位收口。

| 轮次 | 完成边界 | 提交与报告 |
|---|---|---|
| R1 | 契约 §1–§3 落库；README 状态与接入说明、PLAN 一句话定位与 D8 决策同步；当次代码零改动 | `1530e23` · [M107-R1](legacy/M107-R1.md) |
| R2 | 删除 Codex 自建宿主，保留只读能力；源码 / Linux 进程树判据与变体检查落地 | `50fcdea` · [M108-R2](legacy/M108-R2.md) |
| R3 | composer / New session 按能力位呈现，只读入口行为检查完成 | `160936a` · [M109-R3](legacy/M109-R3.md) |

R1 的原始提交仅含 README、POSITIONING、PLAN 与当轮报告；[M122-R16](legacy/M122-R16.md)
核对了提交路径、当前文档及远端进度。无定位差异或新增验收证据时，不再新增只改措辞的定位轮次。

**本文档是契约，不是台账**：定稿后冻结，只有用户改口才动；逐轮的
「实施 / 验收状态」写进当轮 `docs/M*.md`（当前一份见 [M131-R25](legacy/M131-R25.md)），
不再追加到本文档。

尚未完成的是本地隔离 Hermes smoke、herdr TUI prompt 与真窗口复核，
具体前置条件与已有证据见当轮报告的验收表。它们不影响 R1 已交付的事实，也不能因 Go 门禁通过而标成已验。
（herdr-core 的独立接入已由 C1–C7 对真 `hc serve` 落地，不再列在这里。）
herdr prompt 须有独立测试目标，不能向用户工作 pane 发送；真窗口仍交主线复核。
新功能不再是「暂停」状态：方向固定后，新功能按 §1 的体验轴在**桌面端**推进，底座轴只修 bug。

## 复跑 Codex 只读对拍

在仓库根目录用 Bash 执行下面的完整命令；本地须有 Go、Python 3、Git、tar 与提交
`1530e23`（R1，也是 R2 删除前的基线）。旧版本从 Git 导出到临时目录，当前工作区无需切换版本。

```bash
(
  set -euo pipefail
  positioning_dir=$(mktemp -d /tmp/roost-positioning.XXXXXX)
  trap 'rm -rf -- "$positioning_dir"' EXIT
  mkdir "$positioning_dir/before"
  git archive 1530e23 | tar -x -C "$positioning_dir/before"
  (
    cd "$positioning_dir/before"
    go build -o "$positioning_dir/roostd-before" ./cmd/roostd
  )
  go build -o "$positioning_dir/roostd-after" ./cmd/roostd
  python3 scripts/codex-readonly-check.py \
    "$positioning_dir/roostd-before" "$positioning_dir/roostd-after"
)
```

成功判据是 `sessions` / `transcript` / `expand` 三项均输出 `byte-identical`，最后输出
`PASS: nonempty reads, expansion, content and mtime preserved`，命令退出 0。
脚本只读取自己生成的隔离 rollout 样本，验证工具输出折叠 / 展开与内容、mtime 保持；
它不读取用户历史、不运行 agent，覆盖范围限于这些样本。样本含相对当前时间的时间戳，
哈希仅用于同次对拍，不作为跨次运行的固定值。R8 已逐字执行此命令，结果见 [报告](legacy/M114-R8.md)。

## Hermes 运行环境无安装预检

R4 的启动超时发生在依赖准备阶段。**R9 的错误只描述临时 HERMES_HOME，不能据此判定用户
安装缺失或过期。** PM 将选择记录放在当前 home 的 `installs/<install_key>/pm-runtime`；
新建 home 没有记录，即使用户安装健康，原命令也会报 `not installed or outdated`。

下面命令分别检查临时 home 与此安装所属 home 的 PM 记录，并核对已有 runtime 的输入指纹与
依赖导入，并检查用户安装记录指向的应用环境及六项核心依赖。适用于本轮 Linux 安装路径，
需 Python 3 与 `bwrap`；使用 Hermes 内部诊断接口，
升级后需重新核对，不是 roost 的运行依赖。根目录只读、断网，仅临时目录可写，退出即清理；
不调用会获取写锁或租约的 `runtime_python`，不安装、不启动服务，也不复制配置、历史或凭据。

```bash
python3 - <<'PY'
import os
from pathlib import Path
import subprocess
import tempfile

code = '''import json, os, subprocess, sys
from pathlib import Path
sys.path.insert(0, "/home/tar/.hermes/hermes-agent")
from pm.environments import install_state_dir, install_key
from pm.paths import repo_root
from pm.runtime import _inputs, _validate
from pm._uv import _toolchain
project = repo_root()
active = install_state_dir(project) / "pm-runtime"
owner = project.parent / "installs" / install_key(project) / "pm-runtime"
print("ACTIVE_PM_ROOT=" + str(active))
print("OWNER_PM_ROOT=" + str(owner))
for label, root in (("ACTIVE", active), ("OWNER", owner)):
    print(label + "_SELECTION_EXISTS=" + str((root / "selected.json").is_file()))
record = json.loads((owner / "selected.json").read_text())
generation = (owner / record["generation"]).resolve()
assert generation.is_relative_to(owner.resolve())
marker_exists = (generation / "pm-runtime.json").is_file()
print("OWNER_MARKER_EXISTS=" + str(marker_exists))
tools = _toolchain(realize=False)
print("TOOLCHAIN_RECORDED=" + str(tools is not None))
inputs_match = False
if tools:
    identities = (_inputs(project / "pm", tools[1]),
                  _inputs(project / "pm", tools[1], as_spelled=True))
    inputs_match = record.get("inputs") in identities
print("OWNER_INPUTS_MATCH=" + str(inputs_match))
error = _validate(generation / "bin/python", os.environ.copy())
print("OWNER_DEPENDENCY_IMPORTS_OK=" + str(not error))
if error:
    print(error[-600:])
pm_ok = marker_exists and tools is not None and inputs_match and not error
print("OWNER_PM_PREFLIGHT_OK=" + str(pm_ok), flush=True)
owner_state = owner.parent
active_facts = install_state_dir(project) / "facts.json"
print("ACTIVE_APP_FACTS_EXIST=" + str(active_facts.is_file()), flush=True)
facts = json.loads((owner_state / "facts.json").read_text())
app = Path(facts["packages"]["venv"]["environment"]).resolve()
assert app.is_relative_to((owner_state / "environments").resolve())
assert (app / "pyvenv.cfg").is_file()
print("OWNER_APP_SELECTION_VALID=True", flush=True)
probe = """import importlib, sys
failed = False
for name in ('fastapi', 'uvicorn', 'pydantic', 'httpx', 'websockets', 'openai'):
    try:
        importlib.import_module(name)
    except Exception as exc:
        failed = True
        print('APP_IMPORT_' + name + '=FAIL:' + type(exc).__name__, flush=True)
    else:
        print('APP_IMPORT_' + name + '=OK', flush=True)
raise SystemExit(int(failed))
"""
result = subprocess.run([str(app / "bin/python"), "-I", "-B", "-c", probe],
                        env=os.environ.copy(), timeout=20)
print("APP_IMPORT_EXIT=" + str(result.returncode), flush=True)
raise SystemExit(int(not pm_ok or result.returncode != 0))
'''
with tempfile.TemporaryDirectory(prefix="roost-runtime-scope-") as directory:
    root = Path(directory)
    (root / "home").mkdir(mode=0o700)
    env = {k: v for k, v in os.environ.items() if not k.startswith("HERMES_")}
    env.update(HERMES_HOME=str(root / "home"), TMPDIR=directory,
               PYTHONDONTWRITEBYTECODE="1")
    command = [
        "bwrap", "--ro-bind", "/", "/", "--bind", directory, directory,
        "--dev", "/dev", "--proc", "/proc", "--unshare-net",
        "--die-with-parent", "--chdir", directory,
        "/home/tar/.hermes/tools/python-3.14.9+20261021-linux-x64/bin/python3",
        "-I", "-B", "-c", code,
    ]
    result = subprocess.run(command, env=env, timeout=40)
    print("SCOPE_PREFLIGHT_EXIT=" + str(result.returncode), flush=True)
print("TEMP_DIRECTORY_REMOVED=" + str(not root.exists()), flush=True)
raise SystemExit(result.returncode)
PY
```

R17 实跑：`ACTIVE_SELECTION_EXISTS=False`，`OWNER_SELECTION_EXISTS=True`，
`OWNER_MARKER_EXISTS=True`、`TOOLCHAIN_RECORDED=True`、`OWNER_INPUTS_MATCH=True`、
`OWNER_DEPENDENCY_IMPORTS_OK=True`，退出 0 且 `TEMP_DIRECTORY_REMOVED=True`。
R17 的 PM 检查不覆盖应用依赖或模型调用；以上命令在 R18 增加应用环境检查，结果见
[M124-R18](legacy/M124-R18.md)。[R19](legacy/M125-R19.md) 将退出条件收紧：PM 标记、工具链记录、输入指纹、
PM 依赖导入与应用导入全部通过才退出 0；PM 任一项失败也返回非零，不能被应用导入成功覆盖。
临时 home 没有选择记录是预期诊断结果，不作为用户安装失败；本命令仍不证明完整 smoke 通过。
应用检查只读取用户安装的 `facts.json`，校验所指环境在该安装的 `environments/` 内，
再用该环境的解释器在断网、只读安装目录下导入列出的六个第三方模块。它不激活 Hermes、
不获取用户环境的写锁或租约，也不证明全部应用依赖、独立 home 启动或模型 turn 可用。

R18 实跑：`ACTIVE_APP_FACTS_EXIST=False`、`OWNER_APP_SELECTION_VALID=True`；
`fastapi` / `uvicorn` / `pydantic` / `httpx` / `websockets` / `openai` 导入均为 `OK`，
`APP_IMPORT_EXIT=0`、`SCOPE_PREFLIGHT_EXIT=0`、`TEMP_DIRECTORY_REMOVED=True`。

R19 实跑正常环境退出 0；仅在临时命令副本中分别注入 PM 标记缺失、工具链记录缺失、
指纹不匹配、PM 依赖导入失败，均在应用导入成功时退出 1；另加缺失应用模块也退出 1。
六次均清理临时目录；未修改用户安装制造故障，详见 [M125-R19](legacy/M125-R19.md)。

原 R9 命令确实退出 1，但没有检查用户 home 的 PM 记录；撤销由此推导的「用户安装缺失或过期」
结论。R17–R19 的预检不授权修改用户安装，也不证明启动成功。
R23 在已有只读文件系统与 PID namespace 隔离之上增加显式借用 venv 的路径：
`bash scripts/hermes-smoke.sh --skip-turn --runtime-python /absolute/venv/bin/python`。
解释器须已能导入 Hermes；不解析 Python 符号链接、不继承安装选择、不复制用户状态，
并关闭自动安装。该轮真实服务 ready，但 API 返回 profile 初始化要求；准确命令与失败输出见
[M129-R23](legacy/M129-R23.md)。恢复完整验收仍须在独立环境通过真实 send / search / interrupt。


## 隔离 profile 初始化复跑

R24 验证的初始化方式是 Hermes 官方前台 `gateway run`，与 `serve` 使用同一个临时
`HERMES_HOME`；不直接导入存储模块、不读写数据库、不复制用户配置或历史。此命令只用于
开发验收，不接入 roost 的运行流程；产品仍不启动或托管 agent。

在仓库根目录执行，需 Linux、`bwrap`、Go 和下列已具备 Hermes 的 venv（其他安装需替换
`runtime`）。沙箱根目录只读，仅本次临时目录可写；网络 namespace 隔离，使用其内部
loopback 的 9121 端口，不占宿主端口。环境从白名单构造，关闭自动安装；不传入模型或
消息平台凭据，不发消息。前台子进程先终止并等待，PID namespace 回收余下后代，临时
目录自动删除。官方 gateway 在空 home 内创建自己的运行状态；roost 只通过 API 读取。

```bash
python3 - <<'PY'
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile

runtime = '/home/tar/.hermes/installs/5b081fb6df947975/environments/4bb2ae024fdb468a99ae72a6b165d5cc/venv/bin/python'
probe = r'''
import json, os, subprocess, sys, time, urllib.error, urllib.request
from pathlib import Path
root, runtime = Path(sys.argv[1]), sys.argv[2]
base = [runtime, '-I', '-B', '-m', 'hermes_cli.main']
token = os.environ['HERMES_DASHBOARD_SESSION_TOKEN']
url = 'http://127.0.0.1:9121'
children = []
def start(label, args):
    with (root / (label + '.log')).open('w') as log:
        child = subprocess.Popen(base + args, stdout=log, stderr=subprocess.STDOUT)
    children.append(child)
    return child

def sessions_status():
    request = urllib.request.Request(url + '/api/sessions?limit=3', headers={'Authorization': 'Bearer ' + token})
    try:
        with urllib.request.urlopen(request, timeout=2) as response:
            response.read()
            return response.status
    except urllib.error.HTTPError as exc:
        return exc.code
    except (OSError, TimeoutError):
        return 0

try:
    server = start('serve', ['serve', '--isolated', '--skip-build', '--port', '9121'])
    deadline = time.monotonic() + 60
    status = 0
    while time.monotonic() < deadline and server.poll() is None:
        status = sessions_status()
        if status:
            break
        time.sleep(.25)
    print('SESSIONS_BEFORE_GATEWAY=' + str(status), flush=True)
    assert status == 503, 'expected an uninitialized empty profile'
    gateway = start('gateway', ['gateway', 'run'])
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        status = sessions_status()
        if status == 200 or gateway.poll() is not None:
            break
        time.sleep(.25)
    print('SESSIONS_AFTER_GATEWAY=' + str(status), flush=True)
    print('GATEWAY_EXIT=' + str(gateway.poll()), flush=True)
    assert status == 200, 'official gateway did not initialize the profile'
    for args in (['connect'], ['sessions', '--limit', '3'], ['search', '--q', 'roost-empty-profile', '--limit', '3']):
        result = subprocess.run([str(root / 'roostd'), *args, '--hermes-url', url, '--hermes-token', token], capture_output=True, text=True, timeout=20)
        print('ROOST_' + args[0].upper() + '_EXIT=' + str(result.returncode), flush=True)
        print((result.stdout + result.stderr).replace(token, '<redacted>')[-1000:], flush=True)
        assert result.returncode == 0
        if args[0] != 'connect':
            assert json.loads(result.stdout) == [], 'expected empty history'
    print('PASS: official gateway initializes empty-profile API reads; no model turn', flush=True)
finally:
    for child in reversed(children):
        if child.poll() is None:
            child.terminate()
    for child in reversed(children):
        try:
            child.wait(timeout=5)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()
    for label in ('gateway', 'serve'):
        path = root / (label + '.log')
        if path.exists():
            print(label.upper() + '_LOG_TAIL=' + path.read_text(errors='replace')[-1200:].replace(token, '<redacted>'), flush=True)
'''
with tempfile.TemporaryDirectory(prefix='roost-r24-gateway-') as directory:
    root = Path(directory)
    for name in ('home', 'work', 'xdg-config', 'xdg-cache', 'xdg-data', 'xdg-runtime'):
        (root / name).mkdir(mode=0o700)
    subprocess.run(['go', 'build', '-o', str(root / 'roostd'), './cmd/roostd'], check=True)
    env = {'PATH': os.environ['PATH'], 'LANG': 'C.UTF-8',
           'HERMES_HOME': str(root / 'home'), 'TMPDIR': str(root),
           'HERMES_DISABLE_LAZY_INSTALLS': '1', 'PYTHONDONTWRITEBYTECODE': '1',
           'HERMES_DASHBOARD_SESSION_TOKEN': secrets.token_hex(24)}
    for key, suffix in (('CONFIG_HOME', 'config'), ('CACHE_HOME', 'cache'), ('DATA_HOME', 'data'), ('RUNTIME_DIR', 'runtime')):
        env['XDG_' + key] = str(root / ('xdg-' + suffix))
    result = subprocess.run([shutil.which('bwrap') or 'bwrap', '--ro-bind', '/', '/', '--bind', str(root), str(root),
                             '--unshare-pid', '--unshare-net', '--dev', '/dev', '--proc', '/proc', '--die-with-parent',
                             '--chdir', str(root / 'work'), '--', sys.executable, '-I', '-B', '-c', probe, str(root), runtime],
                            env=env, timeout=155)
    code = result.returncode
print('TEMP_REMOVED=' + str(not root.exists()))
raise SystemExit(code)
PY
```

R24 实跑退出 0：`SESSIONS_BEFORE_GATEWAY=503` → `SESSIONS_AFTER_GATEWAY=200`，
`ROOST_CONNECT_EXIT=0`、`ROOST_SESSIONS_EXIT=0`、`ROOST_SEARCH_EXIT=0`，
sessions / search 均为 `[]`，`TEMP_REMOVED=True`。connect 显示 `auth:false`，
因此即便传了临时 token 也不能把这次运行算作鉴权验收。没有历史可验证 transcript，
没有模型 turn 可验证 send / interrupt；这不是 `scripts/hermes-smoke.sh` 全绿记录。
现有 smoke 还未编排 gateway 初始化，且要求 `auth:true`，不能原样宣称其已通过。
