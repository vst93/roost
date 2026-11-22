#!/usr/bin/env python3
"""U11: a one-question clarify answered from the *list row*, on real pixels.

M209-U8 put an approval's labels on the row that needs a person. A clarify had
none: its answer is a map of question ids (`{"answers": {"q-branch": "release"}}`),
which is a form, and a form was left to the panel inside the conversation.

The common clarify, though, is one question with the service's own labels, and
that *is* one press. This round draws those labels on the row and sends the
clarify body (app/needs.asuka's `tapQuestion` / `tapBody`, app/app.asuka's
`pick`). The two facts a unit test cannot see are the ones this probe reads:

  * that the labels are on the row, between the service's prompt line and the
    row's own metadata — not inside a card that was mounted behind an open
    conversation;
  * that pressing one sends `{"q-branch-one": "release"}` on the clarify route,
    once, and that the request then leaves the hub's pending list.

Both processes are the fixture's: the real `internal/hub` in front of a scripted
backend (`scripts/fakehub --one-question`), a real GTK window, a temp
`XDG_CONFIG_HOME`, loopback only. Nothing touches the user's machine.

Usage: python3 scripts/smoke/desktop-clarify-tap.py [--output DIR] [--control]
"""
import argparse
import csv
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
token = 'u11-' + str(os.getpid())
results = []
procs = []
env = {}


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def failed(name, detail):
    results.append(name + ' (FAIL)')
    (out / 'results.json').write_text(json.dumps(results, indent=2))
    print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
    raise SystemExit(1)


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=kwargs.pop('env', env), capture_output=True,
                          text=True, **kwargs)


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=kwargs.pop('env', env), stdout=log,
                                stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc


def stop(proc):
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=8)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


# ---- the window -----------------------------------------------------------

def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
              check=False).stdout.split()
    return ids[0] if ids else None


def place(width=1280, height=1000):
    """Size and move the real window, skipping GTK's 1x1 helper windows."""
    for wid in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                   check=False).stdout.split():
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False).stdout
        values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
        if int(values.get('WIDTH', '0')) <= 100:
            continue
        run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid,
             '20', '20', 'windowactivate', '--sync', wid], check=False)
        time.sleep(1.2)
        return wid
    return None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
    return int(values['X']), int(values['Y'])


def shot(name):
    wid = window()
    if not wid:
        failed(name, 'no roost window')
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=30)
    return path


STRIP = 300


def ocr(path):
    """(text, words with window-pixel boxes) — same two passes as M212/M210.

    The whole-window passes read the 15-point headings; the 3x strips read the
    11-12 point row text and are the only source of click boxes (a box from a
    whole-window pass is at a different scale, and a click aimed at one lands on
    a neighbour).
    """
    texts, rows = [], []
    image = Image.open(path)
    for scale, psm in ((2, '4'), (3, '3')):
        big = out / ('{0}.{1}-{2}.png'.format(path.stem, scale, psm))
        run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm],
                         timeout=60).stdout)
        big.unlink(missing_ok=True)
    for top in range(0, image.size[1], STRIP):
        bottom = min(image.size[1], top + STRIP + 24)
        strip = out / ('{0}.strip{1}.png'.format(path.stem, top))
        run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
            image.size[0], bottom - top, top), str(strip)], timeout=30)
        big = out / ('{0}.strip{1}.3x.png'.format(path.stem, top))
        run(['convert', str(strip), '-resize', '300%', str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6'],
                         timeout=60).stdout)
        tsv = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=60).stdout
        for row in csv.DictReader(io.StringIO(tsv), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': int(row['left']) // 3,
                         'y': top + int(row['top']) // 3,
                         'w': max(1, int(row['width']) // 3),
                         'h': max(1, int(row['height']) // 3)})
        strip.unlink(missing_ok=True)
        big.unlink(missing_ok=True)
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 8, row['y'] // 8)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    unique.sort(key=lambda r: (r['y'], r['x']))
    return '\n'.join(texts), unique


def flat(text):
    return re.sub(r'[\s·•.\-—_|,]+', '', text)


def says(text, want):
    return flat(want) in flat(text)


def word(rows, want, left=0, right=380, top=None, bottom=None):
    for r in rows:
        if r['text'].strip().lower() != want.lower():
            continue
        if not (left <= r['x'] <= right):
            continue
        if top is not None and r['y'] < top:
            continue
        if bottom is not None and r['y'] > bottom:
            continue
        return r
    return None


def row_band(rows):
    """(top, bottom) of the first row's card: under its title, above its metadata."""
    title = next((r for r in rows if r['text'].strip().lower() == 'deploy' and r['x'] < 380), None)
    if title is None:
        return None, None
    metas = [r for r in rows if 'messages' in r['text'].lower() and r['x'] < 380
             and r['y'] > title['y']]
    return title['y'], (min(m['y'] for m in metas) if metas else None)


def header_says(text):
    return re.search(r'\d+\s*needs?\s+you', text, re.I) is not None


def click_at(x, y, then=2.0):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def api(path, base):
    request = urllib.request.Request(base + path, headers={'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def fake_state(base):
    with urllib.request.urlopen(base + '/__fake/state', timeout=10) as response:
        return json.load(response)


# ---- the checks -----------------------------------------------------------

# The fixture's own words (scripts/fakehub/main.go, --one-question). Spelled out
# here so this file fails on the screen, not on a shared constant.
PROMPT = 'which branch do you want to deploy?'
LABELS = ['main', 'release']
TITLE = 'deploy the staging build'
QID = 'q-branch-one'
REQUEST = 'req-clarify-one'


def read_window(name):
    path = shot(name)
    text, rows = ocr(path)
    (out / (name + '.txt')).write_text(text)
    (out / (name + '.rows.json')).write_text(json.dumps(rows, indent=2))
    return text, rows


def check_labels(name='01-list'):
    """The clarify's question and its two labels, on the row, in the service's order."""
    text, rows = read_window(name)
    # The prompt line is one truncated 12-point line; OCR breaks it into words,
    # so the anchor is the word only the request says (`branch`) plus the row's
    # own heading. The session title says `deploy the staging build` — a
    # different sentence, so the two cannot be confused.
    title_y, bottom = row_band(rows)
    if title_y is None or bottom is None:
        failed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
               'no title/metadata line to bound the row: %r' % (text[-700:],))
    prompt = next((r for r in rows if 'branch' in r['text'].lower() and r['x'] < 380
                   and title_y < r['y'] < bottom), None)
    if prompt is None:
        failed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
               'no question line on the row (%r); read: %r' % (PROMPT, text[-700:]))
    found = [(label, word(rows, label, top=title_y, bottom=bottom)) for label in LABELS]
    missing = [label for label, box in found if box is None]
    if missing:
        failed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
               'not on the row: %r; read: %r' % (missing, text[-700:]))
    boxes = [box for _, box in found]
    order = [(b['y'] // 10, b['x']) for b in boxes]
    if order != sorted(order):
        failed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
               'not in the service order: %r' % ([(l, b['x'], b['y']) for l, b in found],))
    if prompt['y'] <= title_y:
        failed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
               'the question is not under the title (%r vs %d)' % (prompt, title_y))
    passed('THE_ROW_CARRIES_THE_CLARIFY_QUESTION_AND_ITS_LABELS',
           'main/release at x=%r y=%r, between the title (y=%d) and the row\'s metadata (y=%d)'
           % ([b['x'] for b in boxes], [b['y'] for b in boxes], title_y, bottom))
    return rows


def main():
    global out, env
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, default=None)
    parser.add_argument('--control', action='store_true',
                        help="also run a copy whose row sends the label on the approval route, "
                             "and require the press to land nothing")
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u11-'))
    out.mkdir(parents=True, exist_ok=True)
    config = out / 'config'
    (config / 'roost').mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo',
               GTK_A11Y='none', LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
               XDG_CONFIG_HOME=str(config), XDG_DATA_HOME=str(out / 'data'),
               XDG_CACHE_HOME=str(out / 'cache'))
    for key in list(env):
        if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
            env.pop(key)

    try:
        fakehub = out / 'fakehub'
        build = run(['go', 'build', '-o', str(fakehub), './scripts/fakehub'], cwd=str(repo),
                    check=False)
        if build.returncode != 0:
            failed('the fixture builds', build.stderr[-1500:])

        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        base = 'http://127.0.0.1:%d' % port
        start([str(fakehub), '--listen', '127.0.0.1:%d' % port, '--token', token,
               '--one-question'], 'fakehub')
        deadline = time.monotonic() + 60
        pending = None
        while time.monotonic() < deadline:
            try:
                pending = api('/api/v1/approvals', base)
                break
            except Exception:
                time.sleep(.3)
        if pending is None:
            failed('the fixture answers', 'no /api/v1/approvals from ' + base)
        # The hub's own words, not this file's: one request, one question, the
        # service's two labels and its own qid.
        questions = pending['approvals'][0].get('questions') or []
        if pending['count'] != 1 or len(questions) != 1 or questions[0].get('id') != QID:
            failed('the fixture answers',
                   'wanted one request with one question %r, got %r' % (QID, pending))
        passed('the fixture answers', '1 pending request, 1 question (%s)' % QID)

        settings = config / 'roost/settings.json'
        settings.write_text(json.dumps({'hub': {'url': base, 'token': token},
                                        'ui': {'theme': 'black'}}))
        os.chmod(settings, 0o600)

        display = next(n for n in range(200, 260)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1100x24', '-nolisten', 'tcp'],
              'xvfb')
        env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            time.sleep(.2)
        start(['openbox'], 'openbox')
        time.sleep(.5)

        dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(repo / 'app')],
                    '01-dev')
        deadline = time.monotonic() + 300
        while time.monotonic() < deadline and window() is None:
            time.sleep(1)
        if window() is None:
            failed('the window opens on the fixture', (out / '01-dev.log').read_text()[-1200:])
        place()
        time.sleep(3)
        passed('the window opens on the fixture', 'display %s, hub :%d' % (env['DISPLAY'], port))

        rows = check_labels('01-list')

        # ---- one press answers the clarify, on the clarify route ----
        release = word(rows, 'release')
        if release is None:
            failed('ONE_PRESS_SENDS_THE_CLARIFY_BODY', 'no release button to press')
        click_at(release['x'] + release['w'] // 2, release['y'] + release['h'] // 2, then=1.0)
        state = None
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            state = fake_state(base)
            if any(c.get('kind') == 'answer' for c in state['calls']):
                break
            time.sleep(.5)
        answers = [c for c in (state or {'calls': []})['calls'] if c.get('kind') == 'answer']
        if len(answers) != 1:
            failed('ONE_PRESS_SENDS_THE_CLARIFY_BODY',
                   '%d clarify answer(s) after one press: %r' % (len(answers), state))
        call = answers[0]
        if call.get('id') != REQUEST or (call.get('answers') or {}) != {QID: 'release'}:
            failed('ONE_PRESS_SENDS_THE_CLARIFY_BODY', 'the fixture was asked %r' % (call,))
        # The approval route must not have been used for a clarify's id: that is
        # the wrong body on the wrong route, and the hub would 400 it.
        if [c for c in state['calls'] if c.get('kind') == 'approve']:
            failed('ONE_PRESS_SENDS_THE_CLARIFY_BODY',
                   'a label went out on the approval route: %r' % (state['calls'],))
        # The fixture sends `pending: null` once it is empty (a nil Go slice), so
        # "nothing left" is a falsy value, not an empty list.
        left = [p['request_id'] for p in (fake_state(base)['pending'] or [])]
        if left:
            failed('ONE_PRESS_SENDS_THE_CLARIFY_BODY', 'still pending: %r' % (left,))
        (out / '02-fake-state.json').write_text(json.dumps(fake_state(base), indent=2))
        passed('ONE_PRESS_SENDS_THE_CLARIFY_BODY',
               'exactly one answer(%s, {%s: release}); nothing left pending' % (REQUEST, QID))

        # ---- the row stops claiming the answered question ----
        time.sleep(2)
        text, after = read_window('03-after')
        band = row_band(after)
        if band[0] is None or band[1] is None:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
                   'no row to read: %r' % (text[-700:],))
        still = [label for label in LABELS if word(after, label, top=band[0], bottom=band[1])]
        if still:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
                   'labels still drawn on the row: %r' % (still,))
        if [r for r in after if 'branch' in r['text'].lower() and r['x'] < 380]:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
                   'the question is still on the row: %r' % (text[-700:],))
        # Nothing else is pending on this fixture, so the header goes too: the
        # row is no longer waiting on a person at all.
        # (The list is re-read by the answer's `answered` event, not by a timer.)
        if header_says(text):
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
                   'a header with nothing pending: %r' % (text[-700:],))
        if not says(text, TITLE):
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
                   'the row itself is missing, so this proves nothing: %r' % (text[-700:],))
        passed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_QUESTION',
               'question gone, two labels gone, no header, the row still there')

        # ---- the control: send the label on the approval route instead ----
        #
        # `pick` is what makes the row send the clarify body. Without it the same
        # press posts `{"choice": "release"}` for a request that has no choices,
        # the hub answers 400, and no answer reaches the fixture — so the press
        # is the same press and the body is what the criterion is about.
        if args.control:
            stop(dev)
            deadline = time.monotonic() + 10
            while window() and time.monotonic() < deadline:
                time.sleep(.2)
            # A fresh fixture: the first one has nothing pending any more.
            with socket.socket() as sock:
                sock.bind(('127.0.0.1', 0))
                port2 = sock.getsockname()[1]
            base2 = 'http://127.0.0.1:%d' % port2
            start([str(fakehub), '--listen', '127.0.0.1:%d' % port2, '--token', token,
                   '--one-question'], 'fakehub-control')
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                try:
                    if api('/api/v1/approvals', base2)['count'] == 1:
                        break
                except Exception:
                    pass
                time.sleep(.3)
            settings.write_text(json.dumps({'hub': {'url': base2, 'token': token},
                                            'ui': {'theme': 'black'}}))
            os.chmod(settings, 0o600)
            patched = out / 'app-approval-route'
            shutil.copytree(repo / 'app', patched,
                            ignore=shutil.ignore_patterns('dist', '.generated'))
            source = (patched / 'app.asuka').read_text()
            broken, count = re.subn(r'pick: rowTap\(requests, s\.id\)\.qid', 'pick: ""', source)
            if count != 1:
                failed('THE_CONTROL_GOES_RED', '%d substitutions in app.asuka' % count)
            (patched / 'app.asuka').write_text(broken)
            dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(patched)],
                        '04-dev-control')
            deadline = time.monotonic() + 300
            while time.monotonic() < deadline and window() is None:
                time.sleep(1)
            place()
            time.sleep(3)
            text, control_rows = read_window('04-control')
            release = word(control_rows, 'release')
            if release is None:
                failed('THE_CONTROL_GOES_RED',
                       'the control draws no label either, so this proves nothing: %r'
                       % (text[-700:],))
            click_at(release['x'] + release['w'] // 2, release['y'] + release['h'] // 2, then=1.0)
            time.sleep(3)
            control_state = fake_state(base2)
            answers = [c for c in control_state['calls'] if c.get('kind') == 'answer']
            if answers:
                failed('THE_CONTROL_GOES_RED',
                       'the approval-route press still answered the clarify: %r' % (answers,))
            if not (fake_state(base2)['pending'] or []):
                failed('THE_CONTROL_GOES_RED',
                       'the control emptied the pending list, so the press landed anyway')
            (out / '05-control-state.json').write_text(json.dumps(control_state, indent=2))
            passed('THE_CONTROL_GOES_RED',
                   'the same press on the approval route answered nothing: 0 answer call(s), '
                   'the request is still pending — the body is what the criterion is about')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(results, indent=2))
        print('U11=PASS %d checks' % len(results), flush=True)
    finally:
        for proc in reversed(procs):
            stop(proc)


if __name__ == '__main__':
    main()