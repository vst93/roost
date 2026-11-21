#!/usr/bin/env python3
"""R6b acceptance: a clarify asked by a real agent, answered in the window.

What is proved here is the product slice, not the transport:

  * the agent asks **two independent questions in one call**, and both appear on
    the window's screen with the service's own labels — the panel's read of
    `/api/v1/approvals`, not the transcript's `status` line;
  * picking a label on the first question and typing the second sends
    `{"answers": {qid: text}}` with the **service's ids**, and the turn continues
    to its reply — which is the proof the answers reached the questions they were
    meant for (a body keyed by the wrong id is an unanswered question, and the
    agent then asks again or gives up);
  * the reply quotes both answers, so the wire proves the values travelled;
  * the same works in the unpacked release, outside the repository.

A clarify exists only while an agent is *blocked waiting for a human*, and the
agent decides whether to ask: a run where the model answers without asking is a
skip, never a failure (that is the shape `scripts/hermes-smoke.sh` already uses
for the same wall).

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
out = Path(os.environ.get('ROOST_R6B_OUTPUT', tempfile.mkdtemp(prefix='roost-r6b-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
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


# The letters OCR reads back unambiguously at the sidebar's size. Digits are not
# in it: measured `MK022011` coming back as `MK0220T1` (the 1 as a T) and
# `MKO05955` (the 0 as an O), and a mark that cannot be read back cannot be
# clicked. Six of these spell a mark this run alone has.
SAFE = 'ABCDEFGHJKMNPQRSUVWXYZ'


def safe_mark(prefix=''):
    """A title only this run has, made of letters the OCR reads back as itself."""
    n = int(time.time() * 1000) ^ os.getpid()
    out = ''
    for _ in range(6):
        out += SAFE[n % len(SAFE)]
        n //= len(SAFE)
    return prefix + out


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


def crop_words(box, name):
    """OCR of one region, at 4x, for text too small for a whole-window pass."""
    wid = window()
    assert wid, 'no roost window'
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    left, top, right, bottom = box
    run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(right - left, bottom - top, left, top),
         '-resize', '400%', str(path.with_suffix('.crop.png'))], timeout=25)
    words = run(['tesseract', str(path.with_suffix('.crop.png')), 'stdout', '-l', 'eng', '--psm', '6'],
                timeout=30).stdout
    path.with_suffix('.crop.txt').write_text(words)
    return words


def click_prefix(prefix, then=2):
    """Click the OCR word that starts with `prefix`.

    A choice the service offered carries its own `(Recommended)` suffix
    (`tools/clarify_tool.py mark_recommended`), and the screen keeps it — the
    person sees the same label the agent's terminal shows. The probe knows the
    words it asked for, not the suffix the service added.
    """
    wid = window()
    assert wid, 'no roost window'
    run(['import', '-window', wid, str(out / 'choice.png')], timeout=20)
    path = out / 'choice.tsv'
    path.write_text(run(['tesseract', str(out / 'choice.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=25).stdout)
    for row in csv.DictReader(io.StringIO(path.read_text()), delimiter='\t', quoting=csv.QUOTE_NONE):
        text = (row.get('text') or '').strip()
        if text.startswith(prefix):
            x = int(row['left']) + int(row['width']) // 2
            y = int(row['top']) + int(row['height']) // 2
            click_at(x, y, then)
            return
    raise AssertionError(('no choice starting with ' + prefix, path.read_text()[:600]))


def answer_field(last=True, then=.5):
    """Click the open question's answer field.

    Not a fixed index: once a label is picked, that question's field shows the
    label instead of its `Your answer` placeholder (measured), so the number of
    placeholders on screen changes as the person answers. The open question is
    the last one, and its field is the last placeholder.
    """
    rows = []
    for row in csv.DictReader(io.StringIO(tsv().read_text()), delimiter='\t', quoting=csv.QUOTE_NONE):
        if (row.get('text') or '').strip() != 'Your':
            continue
        rows.append((int(row['top']), int(row['left']), int(row['width']), int(row['height'])))
    assert rows, ('no answer field on screen', (out / 'locate.tsv').read_text()[:600])
    rows.sort()
    top, left, width, height = rows[-1] if last else rows[0]
    click_at(left + width // 2, top + height // 2, then)


def click_filled(name, then=2):
    """Click the one *filled* (accent) button on screen.

    The Answer button is `variant: .filled`, so its label is white on the accent
    colour and the OCR pass reads nothing of it (measured: the button was on
    screen at 44..132 x 638..696 and every reading of that box came back empty
    or as `-`). Colour is the thing that is actually distinctive about it: the
    only wide accent-filled rectangle in the pane.
    """
    from PIL import Image
    wid = window()
    assert wid, 'no roost window'
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    image = Image.open(path).convert('RGB')
    width, height = image.size
    rows = {}
    for y in range(0, height, 2):
        xs = [x for x in range(0, width, 2)
              if (lambda p: p[2] > 150 and p[2] - p[0] > 40)(image.getpixel((x, y)))]
        # A button is a wide run, not a glyph or a border line.
        if len(xs) >= 20 and xs[-1] - xs[0] > 40:
            rows[y] = (xs[0], xs[-1])
    assert rows, ('no filled button on screen', str(path))
    # The *lowest* wide run: a picked choice is filled too (that is how the panel
    # shows which label was chosen), and it sits above the questions — the
    # Answer button is the last filled control on the card.
    # Only what is inside the card: the pane's own filled controls (the composer's
    # send circle, and anything below) sit under the transcript's count line, so
    # that line is the boundary. Without it the probe clicked the composer's send
    # circle — the lowest wide accent run on the window — and the answers were
    # never sent (measured: the card timed out with the panel looking answered).
    boundary = None
    for row in csv.DictReader(io.StringIO(tsv().read_text()), delimiter='\t', quoting=csv.QUOTE_NONE):
        if (row.get('text') or '').strip() == 'events':
            boundary = int(row['top'])
            break
    ys = [y for y in sorted(rows) if boundary is None or y < boundary - 10]
    assert ys, ('no filled control above the transcript', str(path), boundary)
    best = ys[-1]
    band = [y for y in ys if abs(y - best) < 40]
    top, bottom = min(band), max(band)
    left = min(rows[y][0] for y in band)
    right = max(rows[y][1] for y in band)
    click_at((left + right) // 2, (top + bottom) // 2, then)


def click_exact(label, index=0, then=2):
    """Click the `index`-th OCR word that *is* `label`.

    Not locate_row.py's --word: that one matches a substring, and this probe's
    own scratch directory is named after the button it is about to press
    (measured: the card's prompt `rm -rf roost-r6b-deny-…` matched `deny` first,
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
    work = Path(os.environ['ROOST_R6B_WORK'])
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
    start(['Xvfb', f':{display}', '-screen', '0', '1280x1100x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = f':{display}'
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path(f'/tmp/.X11-unix/X{display}').exists():
        time.sleep(.2)
    assert Path(f'/tmp/.X11-unix/X{display}').exists(), (out / 'xvfb.log').read_text()[-800:]
    start(['openbox'], 'openbox')
    time.sleep(.5)

    seed_mark = safe_mark('MK')
    sid = new_session(base, f'reply with exactly: {seed_mark}', cwd=str(work))['session_id']
    sessions = api(base, '/api/v1/sessions?limit=0')

    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(repo / 'app')], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()
    wait_mark('02-list', seed_mark)
    click_mark(seed_mark)
    assert 'Message this session' in shot('03-session')

    # Two independent questions in one call: one with labels, one open. The
    # labels are this run's own words, so the screen and the wire can be matched
    # without OCR guessing which of two similar phrases was which.
    labels = ('staging-' + safe_mark(), 'production-' + safe_mark())
    tag = 'v' + safe_mark()
    prompt = (f'Use the clarify tool exactly once, with two independent questions in one call. '
              f'Q1: which deployment target? choices: {labels[0]}, {labels[1]}. '
              f'Q2 (no choices, open ended): what release tag? '
              f'After the answers, reply with one line containing both answers verbatim.')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', prompt])
    typed = shot('04-typed')
    # The field shows the *end* of a long prompt (it scrolls), so the mark is the
    # tail's own words rather than "clarify", which is at the start.
    assert 'release tag' in typed, ('the prompt never reached the composer', typed[-600:])
    run(['xdotool', 'key', 'Return'])

    # The card on screen *and* on the wire, at the same moment.
    seen = None
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        pending = [a for a in approvals(base) if a.get('session_id') == sid]
        if pending and (pending[0].get('questions') or []):
            words = shot('05-waiting')
            if 'The agent asked' in words and labels[0] in words:
                seen = pending[0]
                break
        time.sleep(2)
    if not seen:
        (out / 'skip.json').write_text(json.dumps({
            'reason': 'the model did not ask a clarify question this run',
            'transcript': [e.get('text') for e in transcript(base, 'hermes', sid)][-4:],
        }, indent=2))
        print('CLARIFY_CARD_ON_SCREEN=SKIP  the model answered without asking (the agent decides)', flush=True)
        raise SystemExit(0)
    (out / 'card.json').write_text(json.dumps(seen, indent=2))
    questions = seen['questions']
    assert len(questions) == 2, questions
    # The ids are the service's `qid`s: an answer is {qid: text}, and a card
    # without them is the regression M144-F3 fixed.
    assert all(q.get('id') for q in questions), questions
    assert len(questions[0].get('choices') or []) >= 2, questions[0]
    words = (out / '05-waiting.txt').read_text()
    for word in ('1.', '2.', labels[0], labels[1]):
        assert word in words, (word, words[-900:])
    passed('CLARIFY_CARD_SHOWS_BOTH_QUESTIONS_WITH_THE_SERVICE_LABELS',
           'request ' + seen['request_id'])

    # Answer: pick a label on the first question, type the second.
    # A label whose own text the service suffixed with "(Recommended)": the
    # prefix is what this run asked for.
    click_prefix(labels[0])
    # The open question's field: the last `Your answer` placeholder on screen.
    # The pick is re-read before clicking, because picking a label removes the
    # first question's placeholder (its field now shows the label) and a click
    # aimed at the old layout lands on the question's text instead (measured:
    # the typed tag never appeared and the panel stayed unanswered).
    answer_field()
    run(['xdotool', 'type', '--delay', '12', tag])
    (out / 'typed.json').write_text(json.dumps({
        'tag': tag, 'clicked': (out / 'locate.tsv').read_text()[:400],
    }, indent=2))
    filled = shot('06-filled')
    # The field's own text, read from a crop at 4x: a text field's glyphs are
    # small enough that the whole-window OCR pass drops them (measured: the tag
    # was in the field and in the crop, and absent from the 1x screen text).
    # Case-insensitive: the tag starts with a lower-case letter and OCR reads it
    # back as a capital.
    field_words = crop_words((0, 280, 1100, 1000), '06-field')
    assert tag.upper() in field_words.upper(), ('the typed answer never reached the second field', field_words[-600:])
    # The button is at the card's bottom; if it is below the fold the probe says
    # so with the screen rather than with a missing word.
    click_filled('answer')

    # The turn continues: the agent replies with both answers, which is what
    # proves the answers reached their own questions.
    deadline = time.monotonic() + 300
    before = [e for e in transcript(base, 'hermes', sid)
              if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
    reply = None
    while time.monotonic() < deadline:
        now = [e for e in transcript(base, 'hermes', sid)
               if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
        fresh = [e for e in now if e not in before]
        said = (fresh[-1].get('text') or '').upper() if fresh else ''
        if labels[0].upper() in said and tag.upper() in said:
            reply = fresh[-1]['text']
            break
        time.sleep(2)
    (out / 'reply.json').write_text(json.dumps({'reply': reply, 'answers': questions}, indent=2))
    assert reply, ('the turn never quoted both answers', [e.get('text') for e in transcript(base, 'hermes', sid)][-3:])
    time.sleep(2)
    words = shot('07-answered')
    passed('BOTH_ANSWERS_REACHED_THEIR_QUESTIONS', 'picked {0}, typed {1}'.format(labels[0], tag))

    # ---- the unpacked release answers a clarify too ----
    stop(dev)
    time.sleep(1)
    import tarfile
    with tarfile.open(repo / 'app/dist/linux-amd64/roost-0.2.0-linux-amd64.tar.gz') as tar:
        tar.extractall(out / 'unpacked', filter='data')
    release_mark = safe_mark('MR')
    release_sid = new_session(base, f'reply with exactly: {release_mark}', cwd=str(work))['session_id']
    env['ROOST_HUB_URL'] = base
    release = start(['dbus-run-session', '--', str(out / 'unpacked/roost/bin/roost')], '08-release', cwd=out)
    wait_window(release, '08-release', f"Connected - {len(api(base, '/api/v1/sessions?limit=0')['sessions'])}")
    size()
    click('Connect', word=True, then=2.5)
    wait_mark('09-release-list', release_mark)
    click_mark(release_mark)
    assert 'Message this session' in shot('10-release-session')
    x, y, w, h = box('Message this session')
    click_at(x + w // 2, y + h // 2, .5)
    run(['xdotool', 'type', '--delay', '12', prompt])
    assert 'release tag' in shot('11-release-typed')
    run(['xdotool', 'key', 'Return'])
    seen = None
    deadline = time.monotonic() + 300
    while time.monotonic() < deadline:
        pending = [a for a in approvals(base) if a.get('session_id') == release_sid]
        if pending and (pending[0].get('questions') or []):
            words = shot('12-release-card')
            if 'The agent asked' in words and labels[0] in words:
                seen = pending[0]
                break
        time.sleep(2)
    if not seen:
        print('UNPACKED_RELEASE_ANSWERS_A_CLARIFY=SKIP  the model answered without asking', flush=True)
    else:
        click_prefix(labels[0])
        answer_field()
        run(['xdotool', 'type', '--delay', '12', tag])
        click_filled('answer')
        release_before = [e for e in transcript(base, 'hermes', release_sid)
                          if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
        deadline = time.monotonic() + 300
        got = False
        while time.monotonic() < deadline:
            now = [e for e in transcript(base, 'hermes', release_sid)
                   if e.get('role') == 'assistant' and e.get('type') == 'assistant_text']
            fresh = [e for e in now if e not in release_before]
            if fresh and labels[0] in (fresh[-1].get('text') or ''):
                got = True
                break
            time.sleep(2)
        assert got, ('the release window answered but the turn did not continue',
                     [e.get('text') for e in transcript(base, 'hermes', release_sid)][-3:])
        passed('UNPACKED_RELEASE_ANSWERS_A_CLARIFY')
    stop(release)

finally:
    for proc in reversed(procs):
        stop(proc)
    alive = [p.pid for p in procs if p.poll() is None]
    print('LEFTOVER_PROCESSES=' + str(len(alive)), flush=True)
    print('EVIDENCE=' + str(out), flush=True)
