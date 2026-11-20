#!/usr/bin/env python3
"""R6a acceptance: the approval card in the Asuka window, answered by the button.

What is proved here is the product slice, not the transport:

  * a real `hermes serve` (throwaway home, `approvals.mode: ask`) is asked to run
    a command that needs approval, and the request shows up **on the window's
    own screen** while the turn is still blocked — the panel's read, not the
    transcript's `status` line;
  * pressing the service's own `once` button makes the command actually run
    (the scratch directory is gone, which nothing but the command could do),
    and the turn continues to the reply instead of being declined by the
    adapter's two-minute timeout;
  * `deny` is a real answer too: a second turn asking for the same command is
    refused from the window, the directory survives, and the agent is told;
  * the same card works in the unpacked release, outside the repository.

What is *not* proved here: an adapter whose hub answers 501 for /approvals. The
panel's own handling of that is a unit test (app/approvals.asuka); a real 501
needs an adapter with no Approver that still has sessions to open, and this
machine's read-only hubs (codex/herdr) have none — a window with nothing to open
never reaches the panel, so a screenshot of it would prove nothing.

The hub is one this script starts; nothing starts an agent of the user's, and no
agent database is read. The throwaway Hermes home is removed with the run.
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
import tarfile
import tempfile
import time
import urllib.parse
import urllib.request

repo = Path(__file__).resolve().parents[2]
out = Path(os.environ.get('ROOST_R6A_OUTPUT', tempfile.mkdtemp(prefix='roost-r6a-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(out / 'roostd'))
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
locate = repo / 'scripts' / 'asuka-v2-probe' / 'locate_row.py'
token = 'r6a-' + str(os.getpid())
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


def size(width=1100, height=1000):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '60', '20',
         'windowactivate', '--sync', wid])
    time.sleep(.8)


def norm(text):
    """Compare what a person reads, not what the OCR engine guessed.

    The marks this probe clicks are letters and digits, and tesseract reads a
    zero as an `O` in the sidebar's small type (measured: `MK005955` came back as
    `MKO05955`, and a probe that waits for the first spelling never sees the
    row). Only the pairs that actually collide in this font are folded; the rest
    stays exact so a wrong row is still a failure.
    """
    return re.sub(r'[ \t]', '', text.upper()).replace('O', '0').replace('I', '1').replace('L', '1')


def click_mark(mark, then=2.5):
    """Click the sidebar row whose title is `mark`, read through `norm`."""
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'mark.png')], timeout=20)
    path = out / 'mark.tsv'
    path.write_text(run(['tesseract', str(out / 'mark.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout)
    rows = list(csv.DictReader(io.StringIO(path.read_text()), delimiter='\t', quoting=csv.QUOTE_NONE))
    want = norm(mark)
    for row in rows:
        text = row.get('text') or ''
        if text.strip() and want in norm(text):
            x = int(row['left']) + int(row['width']) // 2
            y = int(row['top']) + int(row['height']) // 2
            click_at(x, y, then)
            return
    raise AssertionError(('no row for ' + mark, path.read_text()[:800]))


def click_exact(label, index=0, then=2):
    """Click the `index`-th OCR word that *is* `label`.

    Not locate_row.py's --word: that one matches a substring, and this probe's
    own scratch directory is named after the button it is about to press
    (measured: the card's prompt `rm -rf roost-r6a-deny-…` matched `deny` first,
    the click landed on the prompt text, and the request stayed pending — a
    probe failure that looks exactly like a broken button).
    """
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


def wait_mark(name, mark, timeout=60):
    deadline = time.monotonic() + timeout
    last = ''
    while time.monotonic() < deadline:
        last = shot(name)
        if norm(mark) in norm(last):
            return last
        time.sleep(1)
    raise TimeoutError((name, mark, last[-600:]))


def refresh_list():
    """Ask the list to read the hub again.

    The window reads the session list when it connects and when the button is
    pressed, not on a timer: a session this probe opened through the hub a moment
    ago is not in a list drawn before it existed (measured: the sidebar showed
    the previous run's only row while the new session was already on the wire).
    """
    click('Connect', word=True, then=2.5)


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
    """A session of this run's own, opened through the hub's own route."""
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


def approvals(base):
    return api(base, '/api/v1/approvals')['approvals']


try:
    base = f'http://127.0.0.1:{free_port()}'
    hermes = os.environ.get('ROOST_HERMES_URL', '')
    hermes_token = os.environ.get('ROOST_HERMES_TOKEN', '')
    assert hermes, 'ROOST_HERMES_URL must point at a throwaway hermes serve with approvals.mode: ask'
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
            if [a for a in agents['agents'] if a.get('approvals') is True]:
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

    # ---- the card appears while the turn is blocked, and the button answers ----
    # Everything the probe touches lives in the throwaway instance's own work
    # directory: it is the only place Hermes' sandbox can write (scripts/lib/
    # hermes-smoke-runtime.py binds / read-only), and it is the session's cwd, so
    # the delete the agent is asked to run is a relative one — an absolute
    # `rm -rf /tmp/...` matches Hermes' "delete in root path" rule, which is
    # allowlisted by default and would never ask at all (measured in M144-F3).
    work = Path(os.environ['ROOST_R6A_WORK'])
    tag = 'roost-r6a-' + str(int(time.time()))
    victim = work / tag
    victim.mkdir()
    (victim / 'proof.txt').write_text('the command did not run\n')
    mark = 'MK' + time.strftime('%H%M%S')
    seed = new_session(base, f'reply with exactly: {mark}', cwd=str(work))
    sid = seed['session_id']
    sessions = api(base, '/api/v1/sessions?limit=0')

    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()
    wait_mark('02-list', mark)
    click_mark(mark)
    assert 'Message this session' in shot('03-session')

    # Ask the agent to run a command that needs approval. Typed in the window,
    # so the turn is the window's own and the card has to come from the feed.
    prompt = (f'Run exactly this one shell command and nothing else, then reply with the '
              f'single word DONE: rm -rf {tag}')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', prompt])
    # The typed prompt on screen before Return: a click that missed the field is
    # invisible in the hub's log (no turn was ever started) and shows up here as
    # a field that still holds the placeholder.
    typed = shot('04-typed')
    # The tag's digits, not its letters: OCR reads "r6a" as "réa" in this size
    # (measured), and the digits are what make the tag unique anyway.
    # Only the timestamp part: the tag's own "r6a" contributes a 6 that OCR
    # reads as itself but that is not in the digits it spells out.
    digits = tag.rsplit('-', 1)[-1]
    assert 'rm -rf' in typed and digits in re.sub(r'\D', '', typed), (
        'the prompt never reached the composer', typed[-600:])
    run(['xdotool', 'key', 'Return'])

    # The request on the wire *and* on the screen, sampled together: the panel
    # reads /approvals, so the claim is "a request was pending and the screen
    # showed its prompt", not "the screen eventually showed something".
    seen = None
    deadline = time.monotonic() + 240
    while time.monotonic() < deadline:
        pending = approvals(base)
        if pending:
            words = shot('04-waiting')
            # The card's own heading, and the prompt it carries: a header alone
            # would match a panel that read the request but drew nothing of it.
            if 'The agent asked' in words and tag in words:
                seen = pending[0]
                break
        time.sleep(2)
    assert seen, ('no approval card on screen',
                  (out / '04-waiting.txt').read_text()[-800:] if (out / '04-waiting.txt').exists() else
                  (out / '05-sent.txt').read_text()[-800:] if (out / '05-sent.txt').exists() else 'no frame')
    (out / 'card.json').write_text(json.dumps(seen, indent=2))
    assert seen['kind'] == 'approval', seen
    assert 'once' in seen.get('choices', []), seen
    words = (out / '04-waiting.txt').read_text()
    for word in ('once', 'deny', tag, 'request waiting'):
        assert word in words, (word, words[-800:])
    passed('CARD_ON_SCREEN_WHILE_THE_TURN_IS_BLOCKED', 'request ' + seen['request_id'])

    click_exact('once')
    # The command really ran: only it could remove the directory.
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline and victim.exists():
        time.sleep(1)
    assert not victim.exists(), ('the approved command did not run', str(victim))
    # And the turn continued: the adapter declines an unanswered request, so a
    # reply is the proof the press reached the service.
    deadline = time.monotonic() + 240
    said = []
    while time.monotonic() < deadline:
        said = [e for e in transcript(base, 'hermes', sid) if e.get('role') == 'assistant' and e.get('text')]
        if any('DONE' in e['text'] for e in said):
            break
        time.sleep(2)
    else:
        raise TimeoutError(('the turn did not continue after the approval', said[-2:]))
    time.sleep(2)
    words = shot('05-approved')
    passed('PRESSING_ONCE_RAN_THE_COMMAND_AND_THE_TURN_CONTINUED', tag)

    # ---- deny is an answer too: the command must not run ----
    tag2 = 'roost-r6a-deny-' + str(int(time.time()))
    victim2 = work / tag2
    victim2.mkdir()
    (victim2 / 'proof.txt').write_text('denied\n')
    deny_mark = 'MD' + time.strftime('%H%M%S')
    deny_sid = new_session(base, f'reply with exactly: {deny_mark}', cwd=str(work))['session_id']
    # Back to the list before looking for the new row: the pane is still showing
    # the approved conversation, and a row that is not on screen cannot be
    # clicked (measured: the probe waited for MD… while the previous turn's
    # transcript was the whole screen).
    # The toolbar's two buttons are one OCR line ("Back to sessions Refresh
    # conversation"), so the line's centre is the gap between them and the whole
    # phrase is not one OCR *word* either (measured: both spellings clicked
    # nothing and the pane stayed). The word `Back` is in the first button.
    click('Back', word=True, then=2.5)
    refresh_list()
    wait_mark('06-deny-list', deny_mark)
    click_mark(deny_mark)
    # The pane, before typing into where the composer would be: on the list
    # screen that coordinate is a session row, and the turn then never starts
    # (measured: the probe typed a prompt into nothing and waited 240 s for a
    # card that could not exist).
    wait_text('07-deny-session', 'Message this session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', f'Run exactly this one shell command and nothing else, '
                                             f'then reply with the single word DONE: rm -rf {tag2}'])
    run(['xdotool', 'key', 'Return'])
    deadline = time.monotonic() + 240
    seen = None
    while time.monotonic() < deadline:
        pending = [a for a in approvals(base) if a.get('session_id') == deny_sid]
        if pending:
            words = shot('07-deny-card')
            if 'The agent asked' in words and 'deny' in words:
                seen = pending[0]
                break
        time.sleep(2)
    assert seen, ('no card for the deny turn', (out / '07-deny-card.txt').read_text()[-800:])
    click_exact('deny')
    # Wait for the turn to end, then assert nothing ran. A deny that "worked"
    # because the command never started would be indistinguishable from a deny
    # that was never sent, so the transcript is read for the refusal itself.
    deadline = time.monotonic() + 180
    refused = False
    while time.monotonic() < deadline:
        said = [e.get('text') or '' for e in transcript(base, 'hermes', deny_sid)]
        if any('denied' in t.lower() or 'not approved' in t.lower() or 'DONE' in t for t in said):
            refused = any('denied' in t.lower() or 'not approved' in t.lower() for t in said)
            break
        time.sleep(2)
    (out / 'deny.json').write_text(json.dumps({
        'pending_after': [a for a in approvals(base) if a.get('session_id') == deny_sid],
        'survived': victim2.exists(),
        'refusal_on_the_wire': refused,
        'transcript_tail': said[-3:],
    }, indent=2))
    assert victim2.exists(), 'the denied command ran anyway'
    assert refused, 'the turn never said the command was refused: ' + str(said[-3:])
    passed('DENY_WAS_ANSWERED_AND_THE_COMMAND_NEVER_RAN', tag2)

    # ---- the unpacked release, outside the repository ----
    # The dev window goes first: both windows are called `roost`, so a probe that
    # screenshots "the window" while two are open reads whichever it finds first
    # (measured: the release run asserted against the dev window's screen).
    stop(dev)
    time.sleep(1)
    archive = repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz'
    with tarfile.open(archive) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    release_tag = 'roost-r6a-release-' + str(int(time.time()))
    release_victim = work / release_tag
    release_victim.mkdir()
    release_mark = 'MR' + time.strftime('%H%M%S')
    release_sid = new_session(base, f'reply with exactly: {release_mark}', cwd=str(work))['session_id']
    env['ROOST_HUB_URL'] = base
    release = start(['dbus-run-session', '--', str(out / 'unpacked/roost/bin/roost')], '08-release', cwd=out)
    wait_window(release, '08-release', f"Connected - {len(api(base, '/api/v1/sessions?limit=0')['sessions'])}")
    size()
    refresh_list()
    wait_mark('09-release-list', release_mark)
    click_mark(release_mark)
    assert 'Message this session' in shot('10-release-session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', f'Run exactly this one shell command and nothing else, '
                                             f'then reply with the single word DONE: rm -rf {release_tag}'])
    run(['xdotool', 'key', 'Return'])
    deadline = time.monotonic() + 240
    seen = None
    while time.monotonic() < deadline:
        pending = [a for a in approvals(base) if a.get('session_id') == release_sid]
        if pending:
            words = shot('11-release-card')
            if 'The agent asked' in words:
                seen = pending[0]
                break
        time.sleep(2)
    assert seen, ('no card in the release window', (out / '11-release-card.txt').read_text()[-800:])
    click_exact('once')
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline and release_victim.exists():
        time.sleep(1)
    assert not release_victim.exists(), 'the release window approved but the command did not run'
    stop(release)
    passed('UNPACKED_RELEASE_ANSWERS_THE_CARD', release_tag)

finally:
    for proc in reversed(procs):
        stop(proc)
    alive = [p.pid for p in procs if p.poll() is None]
    print('LEFTOVER_PROCESSES=' + str(len(alive)), flush=True)
    print('EVIDENCE=' + str(out), flush=True)
