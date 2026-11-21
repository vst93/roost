#!/usr/bin/env python3
"""U9: "answer in a tap" on the row itself — the round's claim, read off a real
window's pixels.

M209-U8 put the service's own labels on the *list row* of a session that is
waiting on a person, so answering no longer starts by opening the conversation.
The rule (`app/needs.asuka`'s `tapLabels`, `askId`, `askPrompt`) is held by unit
tests, but a unit test cannot see the two things this probe is about:

  * that the four labels are drawn *on the row*, in the service's order, between
    the prompt line and the row's own metadata — not inside a card that was
    mounted behind an open conversation;
  * that pressing one of them answers *that* request over the wire, once.

So the probe runs the *real* hub fixture (`scripts/fakehub`: real routes, real
bearer check, real SSE framing, a scripted agent that holds an approval open)
and a real GTK window on it, then:

  1. reads the waiting row back with OCR and finds the service's prompt
     ("run: make deploy-staging") and its four labels, in the service's order;
  2. clicks `deny` in the sidebar and asserts the fixture recorded exactly one
     `approve` call, for `req-approval`, with `deny` — the answer went out and
     nothing else did;
  3. asserts the row stops claiming that request: prompt gone, labels gone, the
     row still marked "needs you" (a clarify and a sudo prompt are still
     pending), and the next step says to answer inside the conversation —
     because a clarify has nothing this list can press;
  4. the same window on a hub with nothing pending draws no labels and no
     header, so the buttons are the hub's requests and not a shape the row has.
  5. `--control` rebuilds a patched copy of `app/` with the labels stripped off
     the row and asserts check 2 goes red: the criterion has teeth.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture is loopback-only.

Usage: python3 scripts/smoke/desktop-tap.py [--output DIR] [--control]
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
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
token = 'u9-' + str(os.getpid())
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
    """(text, words with window-pixel boxes) for one screenshot.

    Strips at 3x, because 11–12 point row text is below what a whole-window pass
    resolves (measured in M190-U1: the same words came back clean at 2x and not
    at all at 1x), and one strip at a time, because boxes from a whole-window
    pass are drawn at a different scale and a click aimed at one lands on a
    neighbour (M181's lesson).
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
        # The strip's own text as well as its boxes: the whole-window passes at
        # 2x/3x are what read a 15-point heading, the strips are what read the
        # 11–12 point row text, and a check about row text has to look at both.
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
    """The first OCR box, in the sidebar, spelling `want` (case-insensitive).

    `top`/`bottom` bound it to one row: the label `session` is also a word in the
    title `quiet session 1` further down the list, so a check about the buttons
    has to say which band of the window it means.
    """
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
    """(top, bottom) of the first row's card: under its title, above its metadata.

    A label word (`session`) is also a word in another row's title
    (`quiet session 1`), so every check about the buttons says which band of the
    window it means. `bottom` is None when no metadata line was read — the caller
    then has nothing to bound it with and must not weaken the check silently.
    """
    title = next((r for r in rows if r['text'].strip().lower() == 'deploy' and r['x'] < 380), None)
    if title is None:
        return None, None
    metas = [r for r in rows if 'messages' in r['text'].lower() and r['x'] < 380
             and r['y'] > title['y']]
    return title['y'], (min(m['y'] for m in metas) if metas else None)


def header_says(text):
    """The plural header the list draws while something waits (app/needs.asuka).

    One waiting row reads "1 needs you" and several read "N need you" (the
    i18n plural in app/locales/en.json), so the criterion is the number and the
    words, not a fixed sentence.
    """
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

# The fixture's own words (scripts/fakehub/main.go). Spelled out here so this
# file fails on the screen, not on a shared constant: if the fixture renames a
# request, the probe must be updated on purpose.
PROMPT = 'run: make deploy-staging'
LABELS = ['once', 'session', 'always', 'deny']
TITLE = 'deploy the staging build'


def read_window(name):
    path = shot(name)
    text, rows = ocr(path)
    (out / (name + '.txt')).write_text(text)
    (out / (name + '.rows.json')).write_text(json.dumps(rows, indent=2))
    return text, rows


def check_buttons(name='01-list'):
    """The prompt and the service's labels, on the row, in the service's order."""
    text, rows = read_window(name)
    # The prompt is one truncated line (`lines: 1`), so OCR may break it into
    # words: the token that is only in the request — `deploy-staging` — is the
    # anchor. The session's own title says `deploy the staging build`, which is
    # a different word, so the two cannot be confused.
    prompt = next((r for r in rows if 'deploy-staging' in r['text'].lower() and r['x'] < 380), None)
    if prompt is None or not says(text, PROMPT):
        failed('THE_WAITING_ROW_CARRIES_THE_SERVICE_PROMPT',
               'no %r on the row; read: %r' % (PROMPT, text[-700:]))
    passed('THE_WAITING_ROW_CARRIES_THE_SERVICE_PROMPT', 'read back %r' % (PROMPT,))

    # The band the row's buttons live in: under the title, above the first
    # metadata line below it (`fake · working · 2 messages` is the row's last
    # line). Outside that band a `session` is some other row's title.
    title_y, bottom = row_band(rows)
    if title_y is None or bottom is None:
        failed('THE_SERVICE_LABELS_ARE_BUTTONS_ON_THE_ROW',
               'no title/metadata line to bound the row: %r' % (text[-600:],))
    found = [(label, word(rows, label, top=title_y, bottom=bottom)) for label in LABELS]
    missing = [label for label, box in found if box is None]
    if missing:
        failed('THE_SERVICE_LABELS_ARE_BUTTONS_ON_THE_ROW',
               'not on the row: %r; read: %r' % (missing, text[-700:]))
    boxes = [box for _, box in found]
    # The service's order, left to right (across a wrapped second line too: a
    # label group is read line by line, then left to right).
    order = [(b['y'] // 10, b['x']) for b in boxes]
    if order != sorted(order):
        failed('THE_SERVICE_LABELS_ARE_BUTTONS_ON_THE_ROW',
               'not in the service order: %r' % ([(l, b['x'], b['y']) for l, b in found],))
    title = next((r for r in rows if r['text'].strip().lower() == 'deploy' and r['x'] < 380), None)
    if title is None or prompt['y'] <= title['y']:
        failed('THE_SERVICE_LABELS_ARE_BUTTONS_ON_THE_ROW',
               'title %r is not above the prompt %r' % (title, prompt))
    passed('THE_SERVICE_LABELS_ARE_BUTTONS_ON_THE_ROW',
           'once/session/always/deny at x=%r y=%r, between the title (y=%d) and the '
           'row\'s metadata (y=%d)'
           % ([b['x'] for b in boxes], [b['y'] for b in boxes], title_y, bottom))
    return rows


def main():
    global out, env
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, default=None)
    parser.add_argument('--control', action='store_true',
                        help='also run the stripped-labels copy and require check 2 to go red')
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u9-'))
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
               '--extra-sessions', '2'], 'fakehub')
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                pending = api('/api/v1/approvals', base)
                break
            except Exception:
                time.sleep(.3)
        else:
            failed('the fixture answers', 'no /api/v1/approvals from ' + base)
        if pending['count'] != 3:
            failed('the fixture answers', '%d pending request(s), wanted 3' % pending['count'])
        passed('the fixture answers', '3 pending requests on one session')

        settings = config / 'roost/settings.json'
        settings.write_text(json.dumps({'hub': {'url': base, 'token': token},
                                        'ui': {'theme': 'black'}}))
        os.chmod(settings, 0o600)

        display = next(n for n in range(140, 200)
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
        time.sleep(2)
        passed('the window opens on the fixture', 'display %s, hub :%d' % (env['DISPLAY'], port))

        rows = check_buttons('01-list')

        # ---- one press answers the service ----
        deny = word(rows, 'deny')
        if deny is None:
            failed('ONE_PRESS_ANSWERS_THE_SERVICE', 'no deny button to press')
        click_at(deny['x'] + deny['w'] // 2, deny['y'] + deny['h'] // 2, then=1.0)
        state = None
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            state = fake_state(base)
            if any(c.get('kind') == 'approve' for c in state['calls']):
                break
            time.sleep(.5)
        approves = [c for c in (state or {'calls': []})['calls'] if c.get('kind') == 'approve']
        if len(approves) != 1:
            failed('ONE_PRESS_ANSWERS_THE_SERVICE',
                   '%d approve call(s) after one press: %r' % (len(approves), state))
        call = approves[0]
        if call.get('id') != 'req-approval' or call.get('choice') != 'deny':
            failed('ONE_PRESS_ANSWERS_THE_SERVICE', 'the fixture was asked %r' % (call,))
        left = sorted(p['request_id'] for p in fake_state(base)['pending'])
        if left != ['req-clarify', 'req-sudo']:
            failed('ONE_PRESS_ANSWERS_THE_SERVICE', 'still pending: %r' % (left,))
        (out / '02-fake-state.json').write_text(json.dumps(fake_state(base), indent=2))
        passed('ONE_PRESS_ANSWERS_THE_SERVICE',
               'exactly one approve(req-approval, deny); pending is now %r' % (left,))

        # ---- the row stops claiming the answered request ----
        time.sleep(2)
        text, after = read_window('03-after')
        if [r for r in after if 'deploy-staging' in r['text'].lower()]:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_REQUEST',
                   'the prompt is still on the row: %r' % (text[-700:],))
        band = row_band(after)
        if band[0] is None or band[1] is None:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_REQUEST',
                   'no row to read: %r' % (text[-700:],))
        still = [label for label in LABELS if word(after, label, top=band[0], bottom=band[1])]
        if still:
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_REQUEST',
                   'labels still drawn on the row: %r' % (still,))
        # The row is *still* waiting — a clarify and a sudo prompt are pending on
        # the same session — so this is "the answered request left the row", not
        # "the row left". A row that vanished would pass the two checks above.
        if not (says(text, 'needs you') or header_says(text)):
            failed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_REQUEST',
                   'the row no longer claims to be waiting: %r' % (text[-700:],))
        passed('THE_ROW_STOPS_CLAIMING_THE_ANSWERED_REQUEST',
               'prompt gone, four labels gone, the row still says "needs you"')

        # ---- the next request is not a button, and is not drawn as one ----
        #
        # The clarify's questions have no single label to press (approve.ask is
        # `.questions`, not `.choose`), so the row must say to answer inside the
        # conversation instead of drawing a button that cannot work. The sentence
        # is 2 lines of 12-point text in a 368-point column: read it as words, not
        # as a phrase (a phrase is several OCR boxes and containment finds none).
        wants = any('answer' in r['text'].lower() for r in after if r['x'] < 380)
        if not wants:
            failed('A_REQUEST_WITHOUT_CHOICES_SAYS_WHERE_TO_ANSWER',
                   'no "answer inside the conversation" line; read: %r' % (text[-700:],))
        passed('A_REQUEST_WITHOUT_CHOICES_SAYS_WHERE_TO_ANSWER',
               'the row points at the conversation for the clarify')

        # ---- a hub with nothing waiting draws no labels at all ----
        stop(dev)
        deadline = time.monotonic() + 10
        while window() and time.monotonic() < deadline:
            time.sleep(.2)
        quiet = out / 'fakehub'
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port2 = sock.getsockname()[1]
        start([str(quiet), '--listen', '127.0.0.1:%d' % port2, '--token', token,
               '--extra-sessions', '2', '--no-pending'], 'fakehub-quiet')
        base2 = 'http://127.0.0.1:%d' % port2
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                if api('/api/v1/approvals', base2)['count'] == 0:
                    break
            except Exception:
                time.sleep(.3)
        settings.write_text(json.dumps({'hub': {'url': base2, 'token': token},
                                        'ui': {'theme': 'black'}}))
        os.chmod(settings, 0o600)
        dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(repo / 'app')],
                    '04-dev-quiet')
        deadline = time.monotonic() + 300
        while time.monotonic() < deadline and window() is None:
            time.sleep(1)
        place()
        time.sleep(3)
        text, quiet_rows = read_window('04-quiet')
        drawn = [label for label in LABELS
                 if word(quiet_rows, label, top=row_band(quiet_rows)[0],
                         bottom=row_band(quiet_rows)[1])]
        if drawn:
            failed('A_HUB_WITH_NOTHING_WAITING_DRAWS_NO_LABELS',
                   'labels on screen with nothing pending: %r' % (drawn,))
        if header_says(text):
            failed('A_HUB_WITH_NOTHING_WAITING_DRAWS_NO_LABELS',
                   'a header with nothing pending: %r' % (text[-700:],))
        if not says(text, TITLE):
            failed('A_HUB_WITH_NOTHING_WAITING_DRAWS_NO_LABELS',
                   'the row itself is missing, so this proves nothing: %r' % (text[-700:],))
        passed('A_HUB_WITH_NOTHING_WAITING_DRAWS_NO_LABELS',
               'three rows, no labels, no header')
        stop(dev)

        # ---- the control: strip the labels off the row, the criterion goes red --
        if args.control:
            patched = out / 'app-stripped'
            shutil.copytree(repo / 'app', patched,
                            ignore=shutil.ignore_patterns('dist', '.generated'))
            source = (patched / 'app.asuka').read_text()
            broken, count = re.subn(r'labels: tapLabels\(requests, s\.id\)', 'labels: []', source)
            if count != 1:
                failed('THE_CONTROL_GOES_RED', '%d substitutions in app.asuka' % count)
            (patched / 'app.asuka').write_text(broken)
            # The stripped copy runs on the *pending* hub — the one where the real
            # row draws four buttons — so the only difference is the labels.
            settings.write_text(json.dumps({'hub': {'url': base, 'token': token},
                                            'ui': {'theme': 'black'}}))
            os.chmod(settings, 0o600)
            dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(patched)],
                        '05-dev-stripped')
            deadline = time.monotonic() + 300
            while time.monotonic() < deadline and window() is None:
                time.sleep(1)
            place()
            time.sleep(3)
            text, stripped = read_window('05-stripped')
            red = [label for label in LABELS
                   if word(stripped, label, top=row_band(stripped)[0],
                           bottom=row_band(stripped)[1])]
            if red:
                failed('THE_CONTROL_GOES_RED',
                       'the stripped copy still draws %r' % (red,))
            if not says(text, PROMPT):
                # The prompt is drawn by the same `!labels.isEmpty()` branch, so a
                # stripped row must lose it too — that is what makes the check
                # above about the buttons and not about the OCR.
                passed('THE_CONTROL_GOES_RED',
                       'no labels and no prompt on the stripped copy')
            else:
                failed('THE_CONTROL_GOES_RED',
                       'the prompt is still drawn with the labels stripped')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(results, indent=2))
        print('U9=PASS %d checks' % len(results), flush=True)
    finally:
        for proc in reversed(procs):
            stop(proc)


if __name__ == '__main__':
    main()
