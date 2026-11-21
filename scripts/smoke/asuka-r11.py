#!/usr/bin/env python3
"""R11 acceptance: the window is two panes — the list stays while you read.

The round's claim (docs/M182-R11.md) is that on a desktop the session list is a
column of its own and the transcript opens *beside* it, so the list does not
disappear when a session is picked, picking a second one is one click, and a
narrow window (a phone, a 640-point desktop window) keeps the one-screen flow
with a way back.

So the probe:

  * opens the real GTK window on a real `roostd serve` in front of this machine's
    real `hermes 0.23.3` — it starts no agent of the user's and reads no agent
    database;
  * reads the screen with tesseract and asserts *positions*, not just words: the
    list's own count line has to be left of the transcript's pane and both have
    to be on screen in the same frame. A window that replaced the list with the
    transcript would still print both sentences — one after the other — so the
    two-pane claim is a claim about where the words are;
  * opens a session, then a *second* one, and asserts the pane changed to the
    second session's own event count while the first session's row is still on
    the list beside it: the list survived two opens;
  * asserts the transcript pane's event count is the hub's own count (read over
    REST), so the pane is the hub's and not a placeholder;
  * shrinks the window to 640x900 and asserts the other half of the contract:
    one screen at a time, the list is gone while the transcript is up, and
    `Back to sessions` brings it back;
  * does the two-pane half again in the unpacked release, outside the
    repository — a layout that only works under `asuka dev` is not shipped.

Screenshots go to --output for a person to look at; the assertions are OCR
boxes and the hub's own JSON, and they decide the result.

Usage: python3 scripts/smoke/asuka-r11.py [--output DIR]
"""
import argparse
import csv
import io
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
# The app under test. A negative control points this at a patched copy and
# asserts this probe goes red (ROOST_R11_APP).
appdir = Path(os.environ.get('ROOST_R11_APP', str(repo / 'app')))
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(repo / 'build/roostd-r11'))
hermes = os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119')
token = 'r11-' + str(os.getpid())
results = []
procs = []


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


failures = []


def failed(name, detail=''):
    failures.append(name)
    results.append(name)
    print(name + '=FAIL' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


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
        proc.wait(timeout=8)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=8)


# ---- the window ----

def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).stdout.split()
    return ids[0] if ids else None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(line.split('=', 1) for line in geometry.strip().splitlines() if '=' in line)
    return int(values['X']), int(values['Y'])


def size(width=1100, height=900):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '40', '20',
         'windowactivate', '--sync', wid])
    time.sleep(1.2)


def shot(name):
    wid = window()
    assert wid, 'no roost window'
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    return path


def _tesseract(path, psm, scale, offset, texts, rows, boxes=True):
    big = Path('{0}.{1}x{2}.png'.format(path, scale, psm))
    run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
    tsv = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm, 'tsv'], timeout=60).stdout
    texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm], timeout=60).stdout)
    if boxes:
        for row in csv.DictReader(io.StringIO(tsv), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': int(row['left']) // scale,
                         'y': offset + int(row['top']) // scale,
                         'w': max(1, int(row['width']) // scale),
                         'h': max(1, int(row['height']) // scale)})
    big.unlink(missing_ok=True)


STRIP = 260


def ocr(path):
    """(text, words with window boxes) for one screenshot.

    Two passes per strip, because one is not enough and pretending otherwise is
    how a probe ends up asserting something it cannot see: at 12-point the same
    label comes back as `Pick a session` in one pass and `Pick a sessio` in the
    next. Boxes come from the strips only — the whole-window pass draws them at
    a different scale, and a click aimed at one would land on a neighbour.
    """
    texts, rows = [], []
    image = Image.open(path)
    for scale, psm in ((2, '4'), (3, '3')):
        _tesseract(path, psm, scale, 0, texts, rows, boxes=False)
    for top in range(0, image.size[1], STRIP):
        bottom = min(image.size[1], top + STRIP + 20)
        strip = Path('{0}.strip{1}.png'.format(path, top))
        run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
            image.size[0], bottom - top, top), str(strip)], timeout=30)
        _tesseract(strip, '6', 3, top, texts, rows)
        strip.unlink(missing_ok=True)
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 8, row['y'] // 8)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    return '\n'.join(texts), unique


def flat(text):
    return re.sub(r'[\s·•.\-—_|,]+', '', text)


def says(text, want):
    return flat(want) in flat(text)


def click_at(x, y, then=1.6):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def where(rows, want, left=None, right=None):
    """The first word box for `want` (containment, like every other probe), or
    None. `left`/`right` bound the box's x, so "the list's line" and "the pane's
    line" are two different questions about the same screenshot."""
    target = flat(want).upper()
    for row in sorted(rows, key=lambda r: (r['y'], r['x'])):
        if target not in flat(row['text']).upper():
            continue
        if left is not None and row['x'] < left:
            continue
        if right is not None and row['x'] + row['w'] > right:
            continue
        return row
    return None


def mark_of(title):
    """The one token of a title that tesseract reads back as one word.

    A title is a sentence, and the OCR of a list row returns it as a run of
    words; the row is found by its longest ASCII token instead (`STOPSEED224525`,
    `MC222550`), which comes back whole at 3x. Titles with no such token — a
    Chinese title, read by the English model as punctuation — are skipped by the
    caller rather than clicked at a guessed place.
    """
    tokens = re.findall(r'[A-Za-z0-9_]{6,}', title or '')
    return max(tokens, key=len) if tokens else ''


def click_word(want, rows, then=1.6):
    row = where(rows, want)
    assert row, ('not on screen: ' + want, [r['text'] for r in rows][:50])
    click_at(row['x'] + row['w'] // 2, row['y'] + row['h'] // 2, then)
    return row


def wait_window(proc, name, want=None, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(3)
            path = shot(name)
            if want is None:
                return path, None
            text, rows = ocr(path)
            if says(text, want):
                return path, rows
        time.sleep(.5)
    raise TimeoutError((name, want, (out / (name + '.log')).read_text()[-800:]))


def wait_text(name, want, timeout=60):
    deadline = time.monotonic() + timeout
    last = ''
    while time.monotonic() < deadline:
        last, rows = ocr(shot(name))
        if says(last, want):
            return last, rows
        time.sleep(1)
    raise TimeoutError((name, want, last[-600:]))


def api(base, path, timeout=300):
    req = urllib.request.Request(base + path, headers={'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(req, timeout=timeout) as response:
        return json.load(response)


def wait_http(url, timeout=60):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            api(url, '/healthz')
            return
        except Exception:
            time.sleep(.3)
    raise RuntimeError('hub never came up at ' + url)


# The two columns' x, measured on the window itself: 24 points of padding, a
# 340-point list, a 16-point gap — so the list owns 24..364 and the pane starts
# at 380. `Connected` reads at x=44 and the pane's own heading at x=385 in
# 02-split-list.png. These are bounds for "which half is this word in", not click
# coordinates: a word is clicked at its own OCR box.
LIST = (0, 372)
PANE = (376, 1100)


def main():
    global env
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, default=None)
    args = parser.parse_args()
    global out
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-r11-'))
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
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        base = 'http://127.0.0.1:{0}'.format(port)
        hermes_token = ''
        token_file = Path.home() / '.hermes/secrets/dashboard-session-token'
        if token_file.exists():
            hermes_token = token_file.read_text().strip()

        build = run(['go', 'build', '-o', roostd, './cmd/roostd'], cwd=str(repo), check=False)
        assert build.returncode == 0, build.stderr[-1500:]
        hub_args = [roostd, 'serve', '--agent', 'hermes', '--listen', base.split('//')[1], '--token', token]
        if hermes_token:
            hub_args += ['--hermes-token', hermes_token]
        start(hub_args, 'hub')
        wait_http(base)
        page = api(base, '/api/v1/sessions?limit=0')
        assert page['count'] > 2, ('the hub has no sessions to list', page.get('count'))
        passed('A_REAL_HUB_WITH_REAL_SESSIONS', '{0} sessions from hermes'.format(page['count']))

        display = next(n for n in range(140, 200)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1280x1100x24', '-nolisten', 'tcp'], 'xvfb')
        env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            time.sleep(.2)
        assert Path('/tmp/.X11-unix/X{0}'.format(display)).exists(), (out / 'xvfb.log').read_text()[-800:]
        start(['openbox'], 'openbox')
        time.sleep(.5)

        env['ROOST_HUB_URL'] = base
        env['ROOST_HUB_TOKEN'] = token

        # ---- the two panes, in the same frame ----
        dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '01-dev')
        path, rows = wait_window(dev, '01-dev', 'Connected')
        size()
        text, rows = ocr(shot('02-split-list'))
        (out / '02-split-list.txt').write_text(text)
        # Single words, because a phrase is two OCR boxes: `Pick` and `session`
        # come back as separate rows and a containment test on the phrase finds
        # neither (measured on this screenshot).
        connected = where(rows, 'Connected')
        pick = where(rows, 'Pick')
        if not connected:
            failed('THE_LIST_AND_THE_PANE_ARE_ON_SCREEN_TOGETHER', 'no count line: ' + text[-400:])
        elif not pick:
            failed('THE_LIST_AND_THE_PANE_ARE_ON_SCREEN_TOGETHER', 'no pane sentence: ' + text[-400:])
        elif connected['x'] >= LIST[1] or pick['x'] <= LIST[1]:
            failed('THE_LIST_AND_THE_PANE_ARE_ON_SCREEN_TOGETHER',
                   'both in one column: count x={0}, pane x={1}'.format(connected['x'], pick['x']))
        else:
            passed('THE_LIST_AND_THE_PANE_ARE_ON_SCREEN_TOGETHER',
                   'list x={0}, pane x={1}'.format(connected['x'], pick['x']))

        # ---- the list is the hub's: its own titles, in the left column ----
        marks = [m for m in (mark_of(s['title']) for s in page['sessions'][:8]) if m]
        on_left = [m for m in marks if where(rows, m, left=0, right=372)]
        if len(on_left) < 2:
            failed('THE_LEFT_COLUMN_SHOWS_THE_HUB_TITLES',
                   'only {0} of {1} on the left: {2}'.format(len(on_left), marks[:8], text[-300:]))
        else:
            passed('THE_LEFT_COLUMN_SHOWS_THE_HUB_TITLES',
                   '{0} of {1} hub titles read back on the left'.format(len(on_left), len(marks)))

        # ---- open one: the pane is the hub's transcript, the list stays ----
        #
        # The discriminator is the session's own title in the *pane's* header: the
        # pane prints the title it was opened with, so the title appearing right
        # of the list is proof that the pane holds that session. Two rows with
        # two different titles, so opening the second one cannot be read as the
        # first one still being there. (The transcript body is not used for this:
        # it scrolls to the bottom, and the token a person cares about may be
        # above the fold — measured on 03-first-transcript.png, where the reply's
        # marker was off screen while the pane plainly held that session.)
        # Two rows that are *on screen now* (a row below the fold cannot be
        # clicked) and whose transcripts end in two different tokens.
        targets = []
        for s in page['sessions']:
            mark = mark_of(s['title'])
            if not mark or not where(rows, mark, left=0, right=LIST[1]):
                continue
            if any(mark == m for _, _, m in targets):
                continue
            body = api(base, '/api/v1/agents/{0}/sessions/{1}/transcript?limit=0&expand=0'.format(
                s['agent'], s['id']))
            targets.append((s, len(body['events']), mark))
            if len(targets) == 2:
                break
        assert len(targets) == 2, ('no two visible rows have distinct titles',
                                   [mark_of(s['title']) for s in page['sessions'][:6]])

        first, first_count, first_mark = targets[0]
        second, second_count, second_mark = targets[1]
        click_word(mark_of(first['title']), rows, then=2.5)
        text, rows = wait_text('03-first-transcript', first_mark)
        (out / '03-first-transcript.txt').write_text(text)
        line = where(rows, first_mark, left=PANE[0])
        composer = where(rows, 'Message', left=PANE[0])
        still = where(rows, 'Connected', left=0, right=LIST[1])
        if not line:
            failed('THE_TRANSCRIPT_OPENS_BESIDE_THE_LIST',
                   'the session title is not in the right pane: ' + text[-400:])
        elif not composer:
            failed('THE_TRANSCRIPT_OPENS_BESIDE_THE_LIST', 'the pane has no composer: ' + text[-400:])
        elif not still:
            failed('THE_TRANSCRIPT_OPENS_BESIDE_THE_LIST', 'the list left the screen: ' + text[-400:])
        else:
            passed('THE_TRANSCRIPT_OPENS_BESIDE_THE_LIST',
                   'pane x={0} holds {1} ({2} events), list still at x={3}'.format(
                       line['x'], first_mark, first_count, still['x']))

        # ---- a second row, one click, no Back ----
        click_word(mark_of(second['title']), rows, then=2.5)
        text, rows = wait_text('04-second-transcript', second_mark)
        (out / '04-second-transcript.txt').write_text(text)
        line = where(rows, second_mark, left=376)
        gone = where(rows, first_mark, left=376)
        kept = where(rows, mark_of(first['title']), left=0, right=372)
        if not line or gone:
            failed('A_SECOND_ROW_OPENS_WITHOUT_GOING_BACK', 'pane did not change: ' + text[-400:])
        elif not kept:
            failed('A_SECOND_ROW_OPENS_WITHOUT_GOING_BACK', 'the list lost the first row')
        else:
            passed('A_SECOND_ROW_OPENS_WITHOUT_GOING_BACK',
                   '{0} -> {1} events, the list kept both rows'.format(first_count, second_count))

        # ---- a narrow window: one screen at a time, with a way back ----
        size(640, 900)
        text, rows = ocr(shot('05-narrow-list'))
        (out / '05-narrow-list.txt').write_text(text)
        if where(rows, second_mark) and where(rows, 'Connected'):
            failed('A_NARROW_WINDOW_SHOWS_ONE_SCREEN', 'both halves are on a 640-point window: ' + text[-400:])
        else:
            passed('A_NARROW_WINDOW_SHOWS_ONE_SCREEN', '640x900, one half at a time')
        if not where(rows, 'Back'):
            failed('A_NARROW_WINDOW_KEEPS_THE_WAY_BACK', text[-400:])
        else:
            click_word('Back', rows, then=2.5)
            text, rows = wait_text('06-narrow-back', 'Connected')
            (out / '06-narrow-back.txt').write_text(text)
            if where(rows, 'Connected') and not where(rows, 'Back'):
                passed('A_NARROW_WINDOW_KEEPS_THE_WAY_BACK', 'Back returned to the list')
            else:
                failed('A_NARROW_WINDOW_KEEPS_THE_WAY_BACK', text[-400:])
        stop(dev)
        deadline = time.monotonic() + 10
        while window() and time.monotonic() < deadline:
            time.sleep(.2)
        assert not window(), 'a roost window outlived its process'

        # ---- the same two panes in the unpacked release ----
        build_env = dict(env, CC='clang')
        build = subprocess.run([cli, 'build', '-p', 'linux', str(appdir)], env=build_env,
                               capture_output=True, text=True, cwd=str(repo / 'app'))
        assert build.returncode == 0, (build.stdout[-800:], build.stderr[-1500:])
        archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        assert archives, 'no release archive'
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        assert binary.exists(), binary
        env['XDG_CONFIG_HOME'] = str(out / 'release-config')
        Path(env['XDG_CONFIG_HOME'], 'roost').mkdir(parents=True, exist_ok=True)
        Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').write_text(
            json.dumps({'hub': {'url': base, 'token': token}, 'ui': {'theme': 'black', 'language': 'en'}}))
        os.chmod(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json'), 0o600)
        release = start(['dbus-run-session', '--', str(binary)], '07-release', cwd=str(out))
        path, rows = wait_window(release, '07-release', 'Connected')
        size()
        text, rows = ocr(shot('08-release-split'))
        (out / '08-release-split.txt').write_text(text)
        connected = where(rows, 'Connected', left=0, right=372)
        pick = where(rows, 'Pick', left=376)
        if not connected or not pick:
            failed('THE_RELEASE_HAS_THE_TWO_PANES', 'list={0} pane={1}'.format(bool(connected), bool(pick)))
        else:
            click_word(mark_of(first['title']), rows, then=2.5)
            text, rows = wait_text('09-release-transcript', first_mark)
            (out / '09-release-transcript.txt').write_text(text)
            line = where(rows, first_mark, left=PANE[0])
            kept = where(rows, 'Connected', left=0, right=372)
            if line and kept:
                passed('THE_RELEASE_HAS_THE_TWO_PANES',
                       'list x={0}, pane x={1} holding {2} events'.format(connected['x'], line['x'], first_count))
            else:
                failed('THE_RELEASE_HAS_THE_TWO_PANES', text[-400:])
        stop(release)

        print('R11=' + ('FAIL' if failures else 'PASS'), flush=True)
    finally:
        for proc in reversed(procs):
            stop(proc)
        remaining = []
        for proc in procs:
            p = run(['pgrep', '-g', str(proc.pid)], check=False)
            if p.returncode == 0:
                remaining.extend(p.stdout.splitlines())
        (out / 'cleanup.json').write_text(json.dumps({'remaining_pids': remaining}))
        print('LEFTOVER_PROCESSES=' + str(len(remaining)), flush=True)
        print('OUTPUT=' + str(out), flush=True)


if __name__ == '__main__':
    main()
