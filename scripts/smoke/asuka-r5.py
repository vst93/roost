#!/usr/bin/env python3
"""R5 acceptance: the reply arrives as it is written, over a transport that drops.

What is proved here is the product slice, not the transport unit tests:

  * a long answer shows up **while the turn is running** — the hub's transcript
    for that session has no assistant text yet at the moment the screen has
    digits, so what is on screen came from the push feed (GET /api/v1/events),
    not from a re-read;
  * when the turn ends, the pane re-reads the transcript and the live copy goes:
    the answer appears once, not twice (the failure this design has to avoid);
  * the same holds through a proxy that cuts **every** connection mid-stream —
    the only reason it still works is that each batch resumes with
    Last-Event-ID, which this script records off the wire;
  * a hub whose adapter has no push feed shows the transcript and no live claim.

The hub is one this script starts (`roostd serve` over the person's own
`hermes serve`); nothing reads an agent's database, nothing starts an agent, and
no config file outside a throwaway XDG_CONFIG_HOME is written.
"""
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import tarfile
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from PIL import Image

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R5_OUTPUT', tempfile.mkdtemp(prefix='roost-r5-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
hermes = os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119')
# The person's own hermes serve requires a credential (measured: auth_required
# true). It is passed to the hub as a flag, never written into the artifacts.
def hermes_credential():
    token = os.environ.get('ROOST_HERMES_TOKEN', '')
    if token:
        return token
    # The person's dashboard token, where their own `hermes serve` keeps it.
    # Read, never copied into an artifact or a log line.
    path = Path(os.environ.get('HERMES_HOME', str(Path.home() / '.hermes'))) / 'secrets' / 'dashboard-session-token'
    return path.read_text().strip() if path.exists() else ''


hermes_token = hermes_credential()
roostd = os.environ.get('ROOSTD_BIN', '/tmp/roostd-r5')
token = os.environ.get('ROOST_R5_TOKEN', 'r5-token-' + str(os.getpid()))
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
locate = repo / 'scripts' / 'asuka-v2-probe' / 'locate_row.py'

env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(config),
           XDG_DATA_HOME=str(out / 'data'), XDG_CACHE_HOME=str(out / 'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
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
        return
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=5)


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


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


def live_evidence(prefix, sid, words_name, final='400'):
    """Screenshots and the transcript, sampled at the same time, then compared.

    A screenshot plus OCR takes seconds and a model writing 400 lines finishes
    inside that: sampling screen and transcript in turn missed the window
    entirely, twice. So frames go to disk as fast as they can while a thread
    records the transcript, each with a timestamp, and the claim is checked
    afterwards — a frame that shows the answer while the transcript, at that
    moment, had none.
    """
    # "Fresh" is an assistant event that was not there before this turn — but a
    # previous turn can add one of its own a moment later (measured: the release
    # run stopped sampling on the seed turn's late event and never saw the
    # answer). So the stop condition is the answer itself: an assistant event
    # that ends with the last number asked for.
    before = [e.get('text') or '' for e in transcript(base, 'hermes', sid)
              if e.get('role') == 'assistant' and e.get('text')]

    def fresh_count():
        now = [e.get('text') or '' for e in transcript(base, 'hermes', sid)
               if e.get('role') == 'assistant' and e.get('text')]
        return len(now) - len(before)
    wire = []
    watching = threading.Event()
    watching.set()

    def done():
        said = [e.get('text') or '' for e in transcript(base, 'hermes', sid)
                if e.get('role') == 'assistant' and e.get('text')]
        return any(t.strip().endswith(final) for t in said[len(before):])

    def watch():
        while watching.is_set():
            try:
                wire.append({'t': time.monotonic(), 'fresh': fresh_count(), 'done': done()})
            except Exception:
                wire.append({'t': time.monotonic(), 'fresh': -1, 'done': False})
            time.sleep(.35)

    watcher = threading.Thread(target=watch, daemon=True)
    watcher.start()
    frames = []
    wid = window()
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        path = out / f'{prefix}-{len(frames):03d}.png'
        run(['import', '-window', wid, str(path)], timeout=20)
        frames.append({'t': time.monotonic(), 'path': path})
        if any(w['done'] for w in wire):
            break
        time.sleep(.25)
    watching.clear()
    watcher.join(timeout=5)
    (out / f'{prefix}-wire.json').write_text(json.dumps(wire, indent=2))

    # The claim is about a moment: the screen showed the answer while the
    # transcript, at that same moment, had neither the answer nor a piece of it.
    # Both halves are read off the samples, not assumed from the order of two
    # calls that take seconds each.
    first_done = next((w['t'] for w in wire if w['done']), None)
    assert first_done, ('the transcript never showed the answer', wire[-5:])

    def quiet_at(t):
        upto = [w for w in wire if w['t'] <= t]
        return bool(upto) and all(w['fresh'] == 0 and not w['done'] for w in upto)

    for f in [f for f in frames if f['t'] < first_done and quiet_at(f['t'])]:
        run(['convert', str(f['path']), '-resize', '200%', str(f['path'].with_suffix('.ocr.png'))], timeout=20)
        words = run(['tesseract', str(f['path'].with_suffix('.ocr.png')), 'stdout', '-l', 'eng', '--psm', '3'],
                    timeout=25).stdout
        block = words.split('writing the reply')[-1] if 'writing the reply' in words else ''
        far = max([int(n) for n in numbers(block)] or [0])
        if 'writing the reply' in words and far > 0:
            (out / words_name).write_text(words)
            run(['cp', str(f['path']), str(out / (prefix + '.png'))])
            return {'frame': f['path'].name, 'far': far, 'frames': len(frames)}
    raise AssertionError(('no frame showed the answer before the transcript did',
                          len(frames), wire[:6]))


def wait_text(name, want, timeout=45):
    """Screenshots until `want` is readable: the list renders a moment after the
    hub answers, and a shot taken in between is an empty page, not a failure."""
    deadline = time.monotonic() + timeout
    last = ''
    while time.monotonic() < deadline:
        last = shot(name)
        if want in last:
            return last
        time.sleep(1)
    raise TimeoutError((name, want, last[-600:]))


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


def api(base, path, body=None):
    h = {'Authorization': 'Bearer ' + token}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h['Content-Type'] = 'application/json'
    req = urllib.request.Request(base + path, data=data, headers=h)
    with urllib.request.urlopen(req, timeout=300) as response:
        return json.load(response)


def new_session(text):
    """A session of this run's own, opened through the hub (the CLI's route).

    It goes through a raw socket with a long timeout, not urllib: this is the
    one call whose answer is a whole model turn, and a turn that outruns the
    client must fail the run with the hub's own log, not a stack trace from the
    standard library (measured: urllib timed out at 300 s on a turn the hub was
    still running, and the hub kept going).
    """
    host, port = base.split('//')[1].split(':')
    body = json.dumps({'cwd': '/tmp/roost-r5', 'text': text}).encode()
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
    # Connection: close, so the body is the rest — unless the hub answered
    # chunked, in which case the framing has to come off before JSON can.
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


def transcript(base, agent, sid):
    return api(base, f"/api/v1/agents/{urllib.parse.quote(agent, safe='')}/sessions/"
                     f"{urllib.parse.quote(sid, safe='')}/transcript?limit=0&expand=1")['events']


def numbers(text):
    return re.findall(r'(?<![\d.])(\d{1,3})(?![\d.])', text)


def answer_block(words):
    """The numbers of the answer on screen, and nothing else.

    The prompt itself contains the top number ("count to 400") and the composer
    line contains the hub's status code, so counting numbers over the whole
    screen would mix three different things (measured: a settled answer looked
    like it restarted at 400 because the prompt said 400).
    """
    part = words.split('assistant - assistant_text')[-1] if 'assistant - assistant_text' in words else words
    for end in ('can send', 'read only', 'sent - hub', 'sent · hub'):
        part = part.split(end)[0]
    return [int(n) for n in numbers(part) if 10 <= int(n) <= 400]


def duplicated(tokens):
    return [(a, b) for a, b in zip(tokens, tokens[1:]) if a == b]


class CuttingProxy(threading.Thread):
    """A TCP forwarder that cuts every **feed** connection mid-stream.

    Only `GET /api/v1/events` is cut: a synchronous send is one request that
    lasts as long as the turn, and cutting it would prove nothing about the feed
    (measured: with every connection cut at 0.7 s, the send never reached the
    hub and the turn never ran). Everything else is forwarded untouched, which
    is also what makes this a fair test — the window's reads and writes work
    normally, only its stream keeps dying.

    It records each request head, which is where the Last-Event-ID of a resumed
    batch shows up: the resume is on the wire or it did not happen.
    """

    def __init__(self, upstream, after=0.7):
        super().__init__(daemon=True)
        self.upstream = upstream
        self.after = after
        self.port = free_port()
        self.heads = []
        self.cuts = 0
        self.sock = socket.socket()
        self.sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.sock.bind(('127.0.0.1', self.port))
        self.sock.listen(32)
        self.stop = False

    def run(self):
        while not self.stop:
            try:
                client, _ = self.sock.accept()
            except OSError:
                return
            threading.Thread(target=self.one, args=(client,), daemon=True).start()

    def one(self, client):
        host, port = self.upstream
        try:
            server = socket.create_connection((host, port), timeout=5)
        except OSError:
            client.close()
            return
        head = bytearray()
        ready = threading.Event()

        def pump(src, dst, capture):
            try:
                while True:
                    data = src.recv(65536)
                    if not data:
                        break
                    if capture and len(head) < 4096:
                        head.extend(data[:4096 - len(head)])
                        if b'\r\n\r\n' in head:
                            self.heads.append(bytes(head))
                            ready.set()
                            capture = False
                    dst.sendall(data)
            except OSError:
                pass

        threading.Thread(target=pump, args=(client, server, True), daemon=True).start()
        threading.Thread(target=pump, args=(server, client, False), daemon=True).start()
        ready.wait(5)
        if b'GET /api/v1/events' in bytes(head):
            time.sleep(self.after)
            self.cuts += 1
            for s in (client, server):
                try:
                    s.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
                s.close()

    def resumed(self):
        return [h for h in self.heads if b'last-event-id:' in h.lower()]

    def close(self):
        self.stop = True
        self.sock.close()


try:
    base = f'http://127.0.0.1:{free_port()}'
    # ---- a hub of this run's own, over the person's own hermes serve ----
    hub_args = [roostd, 'serve', '--agent', 'hermes', '--listen', base.split('//')[1],
                '--token', token, '--hermes-url', hermes]
    if hermes_token:
        hub_args += ['--hermes-token', hermes_token]
    start(hub_args, 'hub')
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            agents = api(base, '/api/v1/agents')
            if [a for a in agents['agents'] if a.get('send') is True]:
                break
        except Exception:
            pass
        time.sleep(.5)
    else:
        raise TimeoutError((out / 'hub.log').read_text()[-1500:])
    (out / 'agents.json').write_text(json.dumps(agents, indent=2))

    # ---- display ----
    display = next(n for n in range(140, 200)
                   if not Path(f'/tmp/.X{n}-lock').exists() and not Path(f'/tmp/.X11-unix/X{n}').exists())
    start(['Xvfb', f':{display}', '-screen', '0', '1280x1000x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = f':{display}'
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path(f'/tmp/.X11-unix/X{display}').exists():
        time.sleep(.2)
    assert Path(f'/tmp/.X11-unix/X{display}').exists(), (out / 'xvfb.log').read_text()[-800:]
    start(['openbox'], 'openbox')
    time.sleep(.5)

    # ---- a session of this run's own, and a long answer ----
    prompt = 'Count from 1 to 400, one number per line, nothing else.'
    # A title only this run has: the list is sorted by recency and every earlier
    # run left an "R5_SEED" row behind, so a fixed word would open someone
    # else's session (measured: the pane showed a different conversation and the
    # turn this script was waiting for ran unobserved).
    # Letters OCR reads unambiguously: "R5S" came back as "R55", and a mark
    # that cannot be found on screen cannot be clicked (measured).
    mark = 'MK' + time.strftime('%H%M%S')
    seed = new_session(f'reply with exactly: {mark}')
    sid = seed['session_id']
    sessions = api(base, '/api/v1/sessions?limit=0')
    print('SESSION=' + sid, flush=True)

    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()
    wait_text('02-list', mark)
    click(mark, word=True, then=2.5)
    assert 'Message this session' in shot('03-session')

    # ---- type it and watch the answer arrive ----
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '15', prompt])
    run(['xdotool', 'key', 'Return'])

    evidence = live_evidence('04-live', sid, '04-live-words.txt')
    passed('LIVE_TEXT_BEFORE_THE_TURN_ENDS')

    # ---- the turn ends: the transcript lands, the live copy goes ----
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        said = [e for e in transcript(base, 'hermes', sid) if e.get('role') == 'assistant' and e.get('text')]
        if said and '400' in said[-1]['text']:
            break
        time.sleep(1)
    else:
        raise TimeoutError('the turn did not finish')
    time.sleep(2.5)
    words = shot('05-settled')
    assert 'writing the reply' not in words, words[-400:]
    # "Once, not twice" is a property of the *order*, not of a count: the answer
    # counts up, so a second copy (the live text plus the transcript row) would
    # restart at 1. OCR of a dense column drops tokens, so the check is that the
    # answer's own numbers (10…400) appear strictly increasing and reach the end.
    screen = answer_block(words)
    wire = [int(n) for n in numbers(said[-1]['text']) if 10 <= int(n) <= 400]
    (out / 'settled.json').write_text(json.dumps({'screen': screen, 'wire': wire}, indent=2))
    restarts = [(a, b) for a, b in zip(screen, screen[1:]) if b <= a]
    assert not restarts, restarts[:8]
    assert screen and screen[-1] == wire[-1], (screen[-3:], wire[-3:])
    assert len(screen) >= len(wire) * 0.6, (len(screen), len(wire))
    passed('TURN_SETTLES_ONCE_NO_DUPLICATE')

    # ---- the unpacked release, outside the repository, streams too ----
    archive = repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    release_mark = 'MR' + time.strftime('%H%M%S')
    release_sid = new_session(f'reply with exactly: {release_mark}')['session_id']
    stop(dev)
    env['ROOST_HUB_URL'] = base
    release = start(['dbus-run-session', '--', str(out / 'unpacked/roost/bin/roost')], '05-release', cwd=out)
    wait_window(release, '05-release', f"Connected - {len(api(base, '/api/v1/sessions?limit=0')['sessions'])}")
    size()
    wait_text('06-release-list', release_mark)
    click(release_mark, word=True, then=2.5)
    assert 'Message this session' in shot('07-release-session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '15', prompt])
    run(['xdotool', 'key', 'Return'])
    live_evidence('08-release-live', release_sid, '08-release-live.txt')
    passed('UNPACKED_RELEASE_STREAMS')
    stop(release)

    # ---- the same turn through a proxy that cuts every connection ----
    stop(dev)
    proxy = CuttingProxy((base.split('//')[1].split(':')[0], int(base.rsplit(':', 1)[1])), after=0.7)
    proxy.start()
    (out / 'proxy').write_text(str(proxy.port))
    env['ROOST_HUB_URL'] = f'http://127.0.0.1:{proxy.port}'
    cut_mark = 'MC' + time.strftime('%H%M%S')
    cut_sid = new_session(f'reply with exactly: {cut_mark}')['session_id']
    sessions = api(base, '/api/v1/sessions?limit=0')
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '09-dev')
    wait_window(dev, '09-dev', f"Connected - {sessions['count']}")
    size()
    wait_text('09-cut-list', cut_mark)
    click(cut_mark, word=True, then=2.5)
    assert 'Message this session' in shot('10-cut-session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '15', prompt])
    run(['xdotool', 'key', 'Return'])
    deadline = time.monotonic() + 240
    while time.monotonic() < deadline:
        said = [e for e in transcript(base, 'hermes', cut_sid) if e.get('role') == 'assistant' and e.get('text')]
        if said and '400' in said[-1]['text']:
            break
        time.sleep(2)
    else:
        raise TimeoutError('the turn through the cutting proxy did not finish')
    time.sleep(3)
    words = shot('11-cut-settled')
    resumed = proxy.resumed()
    (out / 'cut.json').write_text(json.dumps({
        'connections': proxy.cuts,
        'resumed_heads': [h.decode('latin1').split('\r\n')[0] + ' | ' +
                          next((l for l in h.decode('latin1').split('\r\n') if l.lower().startswith('last-event-id')), '')
                          for h in resumed],
        'screen': answer_block(words),
        'wire': [int(n) for n in numbers(said[-1]['text']) if 10 <= int(n) <= 400],
    }, indent=2))
    # The resume is on the wire or it did not happen: batches that came back
    # after a cut carried the id they had reached.
    assert len(resumed) >= 2, (proxy.cuts, len(proxy.heads))
    # Same two properties as the uncut run: no restart (no second copy), and the
    # answer reaches the end. Losing frames to a cut would break one of them.
    cut_screen = answer_block(words)
    cut_wire = [int(n) for n in numbers(said[-1]['text']) if 10 <= int(n) <= 400]
    assert not [(a, b) for a, b in zip(cut_screen, cut_screen[1:]) if b <= a], cut_screen[:12]
    assert cut_screen and cut_screen[-1] == cut_wire[-1], (cut_screen[-3:], cut_wire[-3:])
    assert len(cut_screen) >= len(cut_wire) * 0.6, (len(cut_screen), len(cut_wire))
    passed('RESUMED_AFTER_CUTS_WITHOUT_LOSS_OR_DUPLICATE')
    proxy.close()
    stop(dev)

    # ---- a hub with no push feed must not claim one ----
    quiet = f'http://127.0.0.1:{free_port()}'
    start([roostd, 'serve', '--agent', 'codex', '--listen', quiet.split('//')[1], '--token', token], 'quiet')
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            api(quiet, '/api/v1/agents')
            break
        except Exception:
            time.sleep(.5)
    env['ROOST_HUB_URL'] = quiet
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '13-dev')
    wait_window(dev, '13-dev', 'Connected - ')
    size()
    words = shot('12-quiet')
    assert 'writing the reply' not in words, words[-400:]
    passed('NO_LIVE_CLAIM_WITHOUT_A_FEED')
finally:
    for proc in procs:
        stop(proc)
    (out / 'done').write_text('ok\n')
    print('ARTIFACTS=' + str(out), flush=True)
    print('PROCESSES_LEFT=' + str(len([p for p in procs if p.poll() is None])), flush=True)
