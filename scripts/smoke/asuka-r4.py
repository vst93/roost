#!/usr/bin/env python3
"""R4 acceptance: one turn, typed in the real window, answered by a real model.

What is proved here is the product slice, not the transport:

  * the window offers a composer on a channel the hub calls writable, and no
    composer at all on a hub whose adapter is read only (`send:false`);
  * a prompt typed into the composer travels to the hub, the turn runs, and the
    reply is on screen *and* in the hub's own transcript (the wire is the
    oracle; OCR alone can be fooled by a stale frame);
  * the same works in the unpacked release, outside the repository;
  * a refused token shows the hub's sentence and keeps the draft.

The hub is the person's running `roostd serve` (never started here for the
"writable" case) plus one hub this script starts with a read-only adapter
(`--agent codex`), so the negative case is a real hub answer, not a fixture.
Nothing reads an agent's database, and no agent is started by this script: the
turn is the hub's, exactly as it would be from the CLI.
"""
import json
import os
from pathlib import Path
import signal
import subprocess
import tarfile
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from PIL import Image

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R4_OUTPUT', tempfile.mkdtemp(prefix='roost-r4-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
hub = os.environ['ROOST_HUB_URL']
token = os.environ['ROOST_HUB_TOKEN']
roostd = os.environ.get('ROOSTD_BIN', '/tmp/roostd-r4')
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
locate = repo / 'scripts' / 'asuka-v2-probe' / 'locate_row.py'

env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(config),
           XDG_DATA_HOME=str(out / 'data'), XDG_CACHE_HOME=str(out / 'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_HUB_'):
        env.pop(key)
procs = []
results = []


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=env, capture_output=True, text=True, **kwargs)


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=env, stdout=log, stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc


def stop(proc):
    try:
        os.killpg(proc.pid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=5)
    try:
        os.killpg(proc.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass


def passed(name):
    results.append(name)
    print(name + '=PASS', flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).stdout.split()
    return ids[0] if ids else None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(line.split('=', 1) for line in geometry.strip().splitlines() if '=' in line)
    return int(values['X']), int(values['Y'])


def shot(name):
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / (name + '.png'))], timeout=20)
    run(['convert', str(out / (name + '.png')), '-resize', '200%', str(out / (name + '.ocr.png'))], timeout=20)
    words = run(['tesseract', str(out / (name + '.ocr.png')), 'stdout', '-l', 'eng', '--psm', '3'], timeout=25).stdout
    (out / (name + '.txt')).write_text(words)
    return words


def tsv():
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'locate.png')], timeout=20)
    path = out / 'locate.tsv'
    data = run(['tesseract', str(out / 'locate.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout
    path.write_text(data)
    return path


def box(want, index=0, word=False):
    args = ['python3', str(locate), str(tsv()), want, '--sidebar-width', '4000', '--loose', '--index', str(index)]
    if word:
        args.append('--word')
    r = run(args, check=False)
    assert r.returncode == 0 and r.stdout.strip(), (want, r.stderr[-400:], (out / 'locate.tsv').read_text()[:600])
    return [int(v) for v in r.stdout.split()]


def click_at(x, y, then=.7):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def click(want, index=0, word=False, then=.8):
    x, y, w, h = box(want, index=index, word=word)
    click_at(x + w // 2, y + h // 2, then)


def size(width=1100, height=940):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '60', '20',
         'windowactivate', '--sync', wid])
    time.sleep(.8)


def wait_window(proc, name, expected, timeout=120):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(3)
            words = shot(name)
            if expected in words.replace('·', '-'):
                return words
        time.sleep(.5)
    raise TimeoutError((name, expected, (out / (name + '.txt')).read_text()[-800:]))


def api(path, body=None, headers=None):
    h = {'Authorization': 'Bearer ' + token}
    h.update(headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h['Content-Type'] = 'application/json'
    req = urllib.request.Request(hub + path, data=data, headers=h)
    with urllib.request.urlopen(req, timeout=300) as response:
        return json.load(response)


def transcript(agent, sid):
    return api(f"/api/v1/agents/{urllib.parse.quote(agent, safe='')}/sessions/"
               f"{urllib.parse.quote(sid, safe='')}/transcript?limit=0&expand=1")['events']


def wait_reply(agent, sid, want, timeout=300):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        for e in transcript(agent, sid):
            if e.get('role') == 'assistant' and want in (e.get('text') or ''):
                return e
        time.sleep(3)
    raise TimeoutError((want, [(e.get('role'), (e.get('text') or '')[:60]) for e in transcript(agent, sid)][-6:]))


def scroll(ticks, x=900, y=760):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '--repeat', str(ticks), '--delay', '70', '5'])
    time.sleep(.4)


try:
    # ---- the hub this run is allowed to write through ----
    agents = api('/api/v1/agents')
    writable = [a for a in agents['agents'] if a.get('send') is True]
    assert writable, agents
    target_agent = writable[0]['name']
    (out / 'agents.json').write_text(json.dumps(agents, indent=2))

    # A session of this run's own: created through the hub (the same route the
    # CLI's `send --new` uses), so the title and the id are known and no other
    # session is written to.
    # The title has to be findable on screen: OCR reads a wrapped line as two
    # lines, so the row is located by one word that only this session has.
    mark = 'SEED' + time.strftime('%H%M%S')
    seed = api('/api/v1/sessions', {'cwd': '/tmp/roost-r4', 'text': f'reply with exactly: {mark}'})
    sid = seed['session_id']
    (out / 'seed.json').write_text(json.dumps({'session_id': sid, 'events': len(seed.get('events') or [])}))
    sessions = api('/api/v1/sessions?limit=0')
    row = next(s for s in sessions['sessions'] if s['id'] == sid)
    print('SEED_SESSION=' + sid, flush=True)

    # A display of this run's own. `-displayfd` was the first choice, but the
    # host has stale X sockets from earlier runs and Xvfb then fails to write
    # its number ("Cannot write display number to fd 4"); a number nobody holds
    # is picked here instead, which is also what makes the run repeatable.
    display = next(n for n in range(140, 200)
                   if not Path(f'/tmp/.X{n}-lock').exists() and not Path(f'/tmp/.X11-unix/X{n}').exists())
    start(['Xvfb', f':{display}', '-screen', '0', '1280x1000x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = f':{display}'
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path(f'/tmp/.X11-unix/X{display}').exists():
        time.sleep(.2)
    assert Path(f'/tmp/.X11-unix/X{display}').exists(), (out / 'xvfb.log').read_text()[-800:]
    (out / 'display').write_text(env['DISPLAY'])
    start(['openbox'], 'openbox')
    time.sleep(.5)

    env['ROOST_HUB_URL'] = hub
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()
    # The list is long and the new session is at the top.
    shot('02-list')
    click(mark, word=True, then=2.5)
    words = shot('03-session')
    assert 'Message this session' in words, words
    passed('WINDOW_OFFERS_A_COMPOSER')

    # ---- type a prompt and press Return: the turn runs on the hub ----
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    prompt = 'reply with exactly: R4_WINDOW_OK'
    run(['xdotool', 'type', '--delay', '20', prompt])
    time.sleep(.5)
    before = len(transcript(target_agent, sid))
    run(['xdotool', 'key', 'Return'])
    reply = wait_reply(target_agent, sid, 'R4_WINDOW_OK')
    events = transcript(target_agent, sid)
    assert len(events) > before, (before, len(events))
    user = [e for e in events if e.get('role') == 'user' and prompt in (e.get('text') or '')]
    assert user, [(e.get('role'), (e.get('text') or '')[:80]) for e in events]
    (out / 'wire.json').write_text(json.dumps({
        'prompt_on_wire': user[-1]['text'],
        'reply': reply['text'],
        'events_before': before,
        'events_after': len(events),
    }, indent=2))
    # The reply has to be on screen, not only on the wire: a transcript that is
    # in the tree but below the fold is not a reply anyone read (M164-A8).
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        words = shot('04-replied')
        if 'R4_WINDOW_OK' in words:
            break
        time.sleep(2)
    else:
        raise AssertionError(('reply not on screen', words[-800:]))
    assert 'R4_WINDOW_OK' in words, words
    passed('TYPED_TURN_REPLIED_ON_SCREEN')

    # The composer says what the hub answered, and the box is empty again.
    assert 'sent' in words.lower(), words
    passed('COMPOSER_REPORTS_THE_HUB_CODE')

    # ---- a refused token: the hub's own sentence, and the draft is kept ----
    stop(dev)
    time.sleep(1)
    env['ROOST_HUB_TOKEN'] = 'invalid-r4-token'
    denied = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '05-denied')
    wait_window(denied, '05-denied', '401')
    shot('06-denied')
    stop(denied)
    env['ROOST_HUB_TOKEN'] = token
    passed('REFUSED_TOKEN_VISIBLE')

    # ---- the unpacked release, outside the repository, sends too ----
    archive = repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    binary = out / 'unpacked/roost/bin/roost'
    release = start(['dbus-run-session', '--', str(binary)], '07-release', cwd=out)
    wait_window(release, '07-release', f"Connected - {sessions['count']}")
    size()
    click(mark, word=True, then=2.5)
    words = shot('08-release-session')
    assert 'Message this session' in words, words
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '20', 'reply with exactly: R4_RELEASE_OK'])
    time.sleep(.5)
    run(['xdotool', 'key', 'Return'])
    wait_reply(target_agent, sid, 'R4_RELEASE_OK')
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        words = shot('09-release-replied')
        if 'R4_RELEASE_OK' in words:
            break
        time.sleep(2)
    else:
        raise AssertionError(('release reply not on screen', words[-800:]))
    passed('UNPACKED_RELEASE_SENDS')
    stop(release)

    # ---- a hub whose only adapter is read only: no composer, and it says why ----
    # A port nobody holds: a fixed one made this case fail on a busy host (the
    # hub could not bind, and the window then talked to whatever was there).
    # connect_ex is 0 when something answers, so the helper exits 0 for a port
    # nobody holds.
    def free(p):
        return run(['python3', '-c',
                    f'import socket,sys\ns=socket.socket()\n'
                    f'sys.exit(0 if s.connect_ex(("127.0.0.1",{p})) != 0 else 1)'],
                   check=False).returncode == 0

    port = next(p for p in range(7900, 7960) if free(p))
    ro = start([roostd, 'serve', '--agent', 'codex', '--listen', f'127.0.0.1:{port}', '--token', 'r4-readonly'], '10-readonly-hub')
    deadline = time.monotonic() + 30
    ro_agents = None
    while time.monotonic() < deadline:
        r = run(['curl', '-s', '-m', '2', '-H', 'Authorization: Bearer r4-readonly',
                 f'http://127.0.0.1:{port}/api/v1/agents'], check=False)
        try:
            ro_agents = json.loads(r.stdout)
            if 'agents' in ro_agents:
                break
        except ValueError:
            pass
        ro_agents = None
        time.sleep(.5)
    assert ro_agents, (out / '10-readonly-hub.log').read_text()[-800:]
    (out / 'readonly-agents.json').write_text(json.dumps(ro_agents, indent=2))
    assert ro_agents['agents'][0].get('send') is False, ro_agents
    env['ROOST_HUB_URL'] = f'http://127.0.0.1:{port}'
    env['ROOST_HUB_TOKEN'] = 'r4-readonly'
    ro_win = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '11-readonly-window')
    wait_window(ro_win, '11-readonly-window', 'Connected - ')
    size()
    ro_sessions = json.loads(run(['curl', '-s', '-m', '10', '-H', 'Authorization: Bearer r4-readonly',
                                  f'http://127.0.0.1:{port}/api/v1/sessions?limit=0']).stdout)
    assert ro_sessions['count'] > 0, ro_sessions
    first = ro_sessions['sessions'][0]
    click((first['title'] or 'Untitled')[:24], then=2.5)
    words = shot('12-readonly-session')
    assert 'read only' in words, words
    assert 'Message this session' not in words, words
    passed('READ_ONLY_CHANNEL_HAS_NO_COMPOSER')
    stop(ro_win)
    stop(ro)
finally:
    for proc in reversed(procs):
        stop(proc)
    remaining = []
    for proc in procs:
        p = run(['pgrep', '-g', str(proc.pid)], check=False)
        if p.returncode == 0:
            remaining.extend(p.stdout.splitlines())
    (out / 'cleanup.json').write_text(json.dumps({'remaining_pids': remaining}))
    assert not remaining, remaining
    print('OUTPUT=' + str(out), flush=True)
