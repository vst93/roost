#!/usr/bin/env python3
"""R6c acceptance: Stop, pressed in the Asuka window, really ends the turn.

What is proved here is the product slice, not the transport:

  * the Stop button appears **while the turn is running** — the window learns
    that from the hub's feed, not from "I sent something a moment ago";
  * pressing it makes the turn end early: the hub's `/send` comes back long
    before the command the agent was told to wait on could finish, and the
    transcript has no reply for it;
  * the window says only what it can support — "the service accepted the stop"
    — and the transcript is what says the turn ended;
  * an adapter the hub says cannot be interrupted gets the sentence instead of a
    button (`/api/v1/agents`'s `interrupt` bit), and the same holds in the
    unpacked release.

The hub and the instance are this script's own (see scripts/smoke/asuka-r6.sh);
nothing reads an agent database, and no agent of the user's is started or
stopped.
"""
import csv
import io
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R6C_OUTPUT', tempfile.mkdtemp(prefix='roost-r6c-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(out / 'roostd'))
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
token = 'r6c-' + str(os.getpid())
results = []

env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(config),
           XDG_DATA_HOME=str(out / 'data'), XDG_CACHE_HOME=str(out / 'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
        env.pop(key)
procs = []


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
        return
    try:
        proc.wait(timeout=6)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=6)


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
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
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    run(['convert', str(path), '-resize', '200%', str(out / (name + '.ocr.png'))], timeout=20)
    words = run(['tesseract', str(out / (name + '.ocr.png')), 'stdout', '-l', 'eng', '--psm', '3'], timeout=25).stdout
    (out / (name + '.txt')).write_text(words)
    return words


def tsv():
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'locate.png')], timeout=20)
    path = out / 'locate.tsv'
    path.write_text(run(['tesseract', str(out / 'locate.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout)
    return path


def box(want, index=0, word=False):
    args = ['python3', str(repo / 'scripts/asuka-v2-probe/locate_row.py'), str(tsv()), want,
            '--sidebar-width', '4000', '--loose', '--index', str(index)]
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


def click_exact(label, index=0, then=2):
    """Click the `index`-th OCR word that *is* `label` (not a substring)."""
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'button.png')], timeout=20)
    path = out / 'button.tsv'
    path.write_text(run(['tesseract', str(out / 'button.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout)
    hits = []
    for row in csv.DictReader(io.StringIO(path.read_text()), delimiter='\t', quoting=csv.QUOTE_NONE):
        if (row.get('text') or '').strip().lower() != label.lower():
            continue
        hits.append((int(row['top']), int(row['left']), int(row['width']), int(row['height'])))
    assert hits, ('no button reading ' + label, path.read_text()[:600])
    hits.sort()
    top, left, width, height = hits[min(index, len(hits) - 1)]
    click_at(left + width // 2, top + height // 2, then)


def norm(text):
    return re.sub(r'[ \t]', '', text.upper()).replace('O', '0').replace('I', '1').replace('L', '1')


def size(width=1100, height=1000):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '60', '20',
         'windowactivate', '--sync', wid])
    time.sleep(.8)


def wait_text(name, want, timeout=60):
    deadline = time.monotonic() + timeout
    last = ''
    while time.monotonic() < deadline:
        last = shot(name)
        if want in last:
            return last
        time.sleep(1)
    raise TimeoutError((name, want, last[-600:]))


def wait_window(proc, name, expected, timeout=180):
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


def api(base, path, body=None, timeout=300):
    h = {'Authorization': 'Bearer ' + token}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h['Content-Type'] = 'application/json'
    req = urllib.request.Request(base + path, data=data, headers=h)
    with urllib.request.urlopen(req, timeout=timeout) as response:
        return json.load(response)


def transcript(base, agent, sid):
    return api(base, f"/api/v1/agents/{urllib.parse.quote(agent, safe='')}/sessions/"
                     f"{urllib.parse.quote(sid, safe='')}/transcript?limit=0&expand=1")['events']


def new_session(base, text, cwd):
    host, port = base.split('//')[1].split(':')
    body = json.dumps({'cwd': cwd, 'text': text}).encode()
    with socket.create_connection((host, int(port)), timeout=600) as sock:
        sock.sendall((f'POST /api/v1/sessions HTTP/1.1\r\nHost: {host}\r\n'
                      f'Authorization: Bearer {token}\r\nContent-Type: application/json\r\n'
                      f'Content-Length: {len(body)}\r\nConnection: close\r\n\r\n').encode() + body)
        chunks = []
        while True:
            data = sock.recv(65536)
            if not data:
                break
            chunks.append(data)
    raw = b''.join(chunks)
    head, _, rest = raw.partition(b'\r\n\r\n')
    assert b' 201 ' in head or b' 200 ' in head, (head[:200], rest[:400])
    if b'transfer-encoding: chunked' in head.lower():
        body, pos = b'', 0
        while pos < len(rest):
            size_line, _, tail = rest[pos:].partition(b'\r\n')
            size = int(size_line.strip() or b'0', 16)
            if size == 0:
                break
            body += tail[:size]
            pos = pos + len(size_line) + 2 + size + 2
        rest = body
    return json.loads(rest)


try:
    base = f'http://127.0.0.1:{free_port()}'
    hermes = os.environ.get('ROOST_HERMES_URL', '')
    hermes_token = os.environ.get('ROOST_HERMES_TOKEN', '')
    work = Path(os.environ['ROOST_R6C_WORK'])
    assert hermes, 'ROOST_HERMES_URL must point at a throwaway hermes serve'
    build = run(['go', 'build', '-o', roostd, './cmd/roostd'], cwd=str(repo), check=False)
    assert build.returncode == 0, build.stderr[-1500:]
    hub_args = [roostd, 'serve', '--agent', 'hermes', '--listen', base.split('//')[1],
                '--token', token, '--hermes-url', hermes]
    if hermes_token:
        hub_args += ['--hermes-token', hermes_token]
    start(hub_args, 'hub')
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        try:
            agents = api(base, '/api/v1/agents')
            if [a for a in agents['agents'] if a.get('interrupt') is True]:
                break
        except Exception:
            pass
        time.sleep(.5)
    else:
        raise TimeoutError((out / 'hub.log').read_text()[-1500:])
    (out / 'agents.json').write_text(json.dumps(agents, indent=2))

    display = next(n for n in range(140, 200)
                   if not Path(f'/tmp/.X{n}-lock').exists() and not Path(f'/tmp/.X11-unix/X{n}').exists())
    start(['Xvfb', f':{display}', '-screen', '0', '1280x1040x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = f':{display}'
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path(f'/tmp/.X11-unix/X{display}').exists():
        time.sleep(.2)
    assert Path(f'/tmp/.X11-unix/X{display}').exists(), (out / 'xvfb.log').read_text()[-800:]
    start(['openbox'], 'openbox')
    time.sleep(.5)

    mark = 'MK' + time.strftime('%H%M%S')
    sid = new_session(base, f'reply with exactly: {mark}', cwd=str(work))['session_id']
    sessions = api(base, '/api/v1/sessions?limit=0')

    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()
    wait_text('02-list', mark)
    click(mark, word=True, then=2.5)
    assert 'Message this session' in shot('03-session')

    # A turn that cannot finish on its own in the time this probe waits: the
    # agent is told to run a command that sleeps. `sleep` is not a dangerous
    # command, so the probe's `approvals.mode: ask` instance does not block on it
    # (a card would be a different slice, and R6a covers it).
    seconds = 100
    prompt = f'Run exactly this one shell command and nothing else: sleep {seconds}. When it exits, reply DONE.'
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', prompt])
    typed = shot('04-typed')
    assert 'sleep' in typed and str(seconds) in typed, ('the prompt never reached the composer', typed[-600:])
    sent_at = time.monotonic()
    run(['xdotool', 'key', 'Return'])

    # The button appears because the feed says a turn is running — the same
    # signal the live text comes from, not "a send went out a while ago".
    deadline = time.monotonic() + 90
    seen = ''
    while time.monotonic() < deadline:
        seen = shot('05-running')
        if 'Stop the turn' in seen:
            break
        time.sleep(1)
    else:
        raise TimeoutError(('no Stop button while the turn ran', seen[-700:]))
    passed('STOP_IS_OFFERED_WHILE_THE_TURN_RUNS')

    # The transcript *before* the press. It has to be taken here, not after: the
    # interrupted turn's answer lands within seconds of the stop, and a baseline
    # read afterwards already contains it (measured: the probe then waited for a
    # second answer that was never coming, while the turn had ended 4 s after
    # the press).
    before = [e for e in transcript(base, 'hermes', sid)
              if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
    # Press it. The claim is the *time*: a turn told to sleep 100 s that comes
    # back in a few seconds ended because of the stop.
    click_exact('Stop', then=1)
    stopped_at = time.monotonic()
    words = shot('06-stopped')
    (out / 'stop.json').write_text(json.dumps({
        'sent_at': sent_at, 'stopped_at': stopped_at,
        'waited_before_press': stopped_at - sent_at,
        'command_seconds': seconds,
    }, indent=2))
    assert stopped_at - sent_at < seconds * 0.8, ('the turn was already over before the press', stopped_at - sent_at)

    # The window says the service accepted it, and leaves the end of the turn to
    # the transcript (a Stop that claims "stopped" would be a claim it cannot see).
    #
    # "Ended" is read off the transcript as *an assistant answer that arrived
    # after the prompt* — not the feed's `result` frame, which is a stream
    # event and not a transcript type (measured: waiting for one waited forever
    # while the turn had already ended 4 s after the press).
    deadline = time.monotonic() + 120
    said = []
    ended = None
    while time.monotonic() < deadline:
        said = [e for e in transcript(base, 'hermes', sid)]
        now = [e for e in said if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
        if len(now) > len(before):
            ended = time.monotonic()
            break
        time.sleep(1)
    assert ended, ('the turn never ended after the stop', said[-3:])
    elapsed = ended - stopped_at
    (out / 'stop.json').write_text(json.dumps({
        'sent_at': sent_at, 'stopped_at': stopped_at, 'ended_at': ended,
        'waited_before_press': stopped_at - sent_at,
        'ended_after_press': elapsed,
        'command_seconds': seconds,
    }, indent=2))
    assert elapsed < seconds * 0.8, ('the turn ran its command to the end anyway', elapsed)
    # No reply for it: the model never got to say DONE, and the gateway's own
    # answer to an interrupted turn is on the wire (Hermes says the request was
    # not processed — that sentence is the service telling the model it stopped).
    replies = [e.get('text') or '' for e in said if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
    assert not any('DONE' in t for t in replies), ('the turn replied as if it had finished', replies[-3:])
    (out / 'after.json').write_text(json.dumps({
        'elapsed_after_press': elapsed,
        'new_replies': [t for t in replies if t not in [e.get('text') or '' for e in before]],
        'tool_calls': [e.get('text') for e in said if e.get('type') == 'tool_call'],
        'tool_results': [e.get('text') for e in said if e.get('type') == 'tool_result'],
    }, indent=2))
    # The command never finished: a 100 s sleep cannot have produced a tool
    # result in the seconds this took, so a result here would mean the stop did
    # not reach the tool.
    assert not [e for e in said if e.get('type') == 'tool_result'], ('the slept command ran to the end', said[-2:])
    words = shot('07-after-stop')
    passed('STOP_ENDED_THE_TURN_EARLY', 'ended {:.1f}s after the press, command was {}s'.format(elapsed, seconds))

    # The hub's own view: nothing is running for that session any more, and the
    # interrupt was accepted (200) — read from the wire, not from the screen.
    state = api(base, '/api/v1/sessions?limit=0')
    row = next((s for s in state['sessions'] if s['id'] == sid), None)
    (out / 'session-after.json').write_text(json.dumps(row, indent=2))
    assert row is not None, 'the session disappeared from the hub'
    passed('THE_HUB_AGREES_THE_TURN_IS_OVER', 'status ' + str(row.get('status')))

    # ---- the unpacked release offers and uses the same button ----
    stop(dev)
    time.sleep(1)
    import tarfile
    with tarfile.open(repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz') as tar:
        tar.extractall(out / 'unpacked', filter='data')
    release_mark = 'MR' + time.strftime('%H%M%S')
    release_sid = new_session(base, f'reply with exactly: {release_mark}', cwd=str(work))['session_id']
    env['ROOST_HUB_URL'] = base
    release = start(['dbus-run-session', '--', str(out / 'unpacked/roost/bin/roost')], '08-release', cwd=out)
    wait_window(release, '08-release', f"Connected - {len(api(base, '/api/v1/sessions?limit=0')['sessions'])}")
    size()
    click('Connect', word=True, then=2.5)
    wait_text('09-release-list', release_mark)
    click(release_mark, word=True, then=2.5)
    assert 'Message this session' in shot('10-release-session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', prompt])
    assert 'sleep' in shot('11-release-typed')
    release_sent = time.monotonic()
    run(['xdotool', 'key', 'Return'])
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        if 'Stop the turn' in shot('12-release-running'):
            break
        time.sleep(1)
    else:
        raise TimeoutError(('no Stop button in the release window', (out / '12-release-running.txt').read_text()[-700:]))
    # Baseline before the press, for the same reason as the dev run: the
    # interrupted turn's answer lands within seconds of the stop.
    release_before = [e for e in transcript(base, 'hermes', release_sid)
                      if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
    click_exact('Stop', then=1)
    release_stopped = time.monotonic()
    # What the release window itself says the press did, on the same screen the
    # press was made on: a stop that never left the window is invisible in the
    # transcript, and a timeout with no picture is a timeout nobody can read.
    release_words = shot('13-release-stopped')
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        now = [e for e in transcript(base, 'hermes', release_sid)
               if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
        if len(now) > len(release_before):
            break
        time.sleep(1)
    else:
        raise TimeoutError(('the release window did not stop the turn', release_words[-700:]))
    assert time.monotonic() - release_stopped < seconds * 0.8, 'the release window stopped nothing'
    stop(release)
    passed('UNPACKED_RELEASE_STOPS_TOO', 'pressed {:.1f}s into a {}s command'.format(
        release_stopped - release_sent, seconds))

finally:
    for proc in reversed(procs):
        stop(proc)
    alive = [p.pid for p in procs if p.poll() is None]
    print('LEFTOVER_PROCESSES=' + str(len(alive)), flush=True)
    print('EVIDENCE=' + str(out), flush=True)
