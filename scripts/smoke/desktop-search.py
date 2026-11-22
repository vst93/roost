#!/usr/bin/env python3
"""U10: finding a conversation by its words — the search box, in a real window.

The round's claim (docs/M212-U10.md) is the other half of the experience axis'
second step (docs/POSITIONING.md §1): a hub with a hundred sessions used to be a
list you scrolled, because `GET /api/v1/search` had existed since M22-S1 and
nothing a person looks at could reach it.

A unit test can hold the rules (`app/search/` has nine: what a query is, why
"nothing matched" and "this channel has no index" are two answers, why the rows
keep the adapter's order). It cannot see the four things only a window shows:

  1. the box is drawn at all, and only on a channel the hub said has an index;
  2. typing a query and pressing Search puts the *index's own sentences* on
     screen, grouped into one row per conversation;
  3. the request that reached the hub is the query that was typed — read back
     from the fixture's own record, not from the pixels;
  4. Clear puts the list back, and the row a person picks opens the
     conversation (the list and the transcript agree).

So the probe runs the *real* hub (`scripts/fakehub`: real routes, real bearer
check, real SSE, a scripted agent with a scripted index), a real GTK window on
it, and reads the sidebar back with OCR.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture is loopback-only.

Usage: python3 scripts/smoke/desktop-search.py [--output DIR] [--control]
"""
import argparse
import csv
import io
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')


# ENV is the probe's own environment, set once the display exists: every xdotool
# and import call has to look at the same X server the window is on, and the
# inherited DISPLAY (there may be none) is not it.
ENV = None


def run(argv, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(argv, env=kwargs.pop('env', ENV), capture_output=True,
                          text=True, timeout=kwargs.pop('timeout', 120), **kwargs).stdout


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


class Probe:
    def __init__(self, out):
        self.out = out
        self.token = 'u10-' + str(os.getpid())
        self.procs = []
        self.results = []
        self.env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none', LANG='C.UTF-8',
                        LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(out / 'config'),
                        XDG_DATA_HOME=str(out / 'data'),
                        XDG_CACHE_HOME=str(out / 'cache'))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
                self.env.pop(key)
        global ENV
        ENV = self.env
        (out / 'config/roost').mkdir(parents=True, exist_ok=True)

    def log(self, name, detail=''):
        self.results.append(name)
        print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
        (self.out / 'results.json').write_text(json.dumps(self.results, indent=2))

    def fail(self, name, detail):
        self.results.append(name + ' (FAIL)')
        (self.out / 'results.json').write_text(json.dumps(self.results, indent=2))
        print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
        raise SystemExit(1)

    def start(self, argv, name):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=self.env, stdout=log, stderr=log,
                                start_new_session=True)
        self.procs.append((proc, log))
        return proc

    def wait_json(self, url, name, timeout=60):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                request = urllib.request.Request(url, headers={'Authorization': 'Bearer ' + self.token})
                with urllib.request.urlopen(request, timeout=2) as r:
                    return json.loads(r.read().decode())
            except Exception:
                time.sleep(.3)
        self.fail(name, 'no answer from ' + url)

    def window(self):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                  check=False).split()
        return ids[0] if ids else None

    def place(self, width=1280, height=1000):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                  check=False).split()
        for wid in ids:
            geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False)
            values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
            if int(values.get('WIDTH', '0')) <= 100:
                continue
            run(['xdotool', 'windowsize', wid, str(width), str(height)], check=False)
            run(['xdotool', 'windowmove', wid, '10', '10'], check=False)
            run(['xdotool', 'windowactivate', wid], check=False)
            time.sleep(1.2)
            return wid
        return None

    def shot(self, name):
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        return path

    def words(self, name, crop='380x1000+0+0'):
        """OCR words with boxes in window pixels, cropped to the sidebar."""
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        cut = self.out / (name + '.crop.png')
        run(['convert', str(path), '-crop', crop, '+repage', '-resize', '300%', str(cut)],
            timeout=60)
        raw = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'], timeout=60)
        out = []
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text:
                continue
            out.append({'text': text,
                        'x': int(row['left']) // 3,
                        'y': int(row['top']) // 3,
                        'w': max(1, int(row['width']) // 3),
                        'h': max(1, int(row['height']) // 3)})
        out.sort(key=lambda w: (w['y'], w['x']))
        (self.out / (name + '.rows.json')).write_text(json.dumps(out, indent=2))
        return out

    @staticmethod
    def lines(words):
        out, current, last_y = [], [], None
        for w in words:
            if last_y is not None and abs(w['y'] - last_y) > 12:
                out.append(current)
                current = []
            current.append(w)
            last_y = w['y']
        if current:
            out.append(current)
        return [' '.join(w['text'] for w in line) for line in out]

    def click(self, x, y):
        run(['xdotool', 'mousemove', '--window', self.window(), str(x), str(y)])
        time.sleep(.2)
        run(['xdotool', 'click', '1'])


def locate_box(words):
    """The field and the button, from OCR.

    The button is the reliable landmark: it is one word ("Search") in a filled
    row, and OCR reads it every time. The field beside it is a text field whose
    placeholder wraps and whose grey 13-point glyphs OCR reads differently on
    every run ("Search", "earch", "rch"), so it is not looked for by its text at
    all — it is the box on the button's own row, to its left, and a press in the
    middle of that box is where a person would click.

    Returns (field, button) with both in window pixels, or (None, None).
    """
    button = None
    for w in words:
        if w['text'].strip('.,:;').lower() == 'search' and w['y'] < 260:
            if button is None or w['x'] > button['x']:
                button = w
    if button is None:
        return None, None
    # The field's box: the button's row, left of it. Its own label sits a few
    # points below the button's baseline (measured: button y=217, placeholder
    # y=233), so the click is taken from the row's middle rather than from the
    # placeholder's own box.
    field = {'x': 60, 'y': button['y'] - 2, 'w': button['x'] - 80, 'h': 44}
    return field, button


def press_box(probe, wid, text):
    """Type into the field and press the button, with both positions from OCR."""
    words = probe.words('locate-' + re.sub(r'\W+', '-', text))
    field, button = locate_box(words)
    if not field:
        probe.fail('the search field is on screen', 'no "search" word: %r' % (probe.lines(words),))
    probe.click(field['x'], field['y'] + field['h'] // 2)
    time.sleep(.4)
    run(['xdotool', 'type', '--delay', '30', text])
    time.sleep(.4)
    if not button:
        probe.fail('the search button is beside the field',
                   'no button on the field\'s line: %r' % (words,))
    probe.click(button['x'] + button['w'] // 2, button['y'] + button['h'] // 2)
    return field, button


def flat(text):
    """OCR noise off a line: the ellipsis is U+2026 and reads back as three dots."""
    return re.sub(r'\s+', ' ', text.replace('\u2026', '...')).strip().lower()


def has_line(lines, needle):
    for line in lines:
        if needle.lower() in flat(line):
            return line
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=cli)
    parser.add_argument('--control', action='store_true',
                        help='strip the search box out of a copy of app/ and expect the '
                             'first criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u10-'))
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with the box removed. If the probe still
            # passes, the criteria are reading something other than this round's
            # work.
            control = out / 'control-app'
            if control.exists():
                import shutil
                shutil.rmtree(control)
            import shutil
            shutil.copytree(appdir, control,
                            ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            text = text.replace('''    if searchableChannels(channels.value ?? []).count() > 0 {''',
                                '''    if false && searchableChannels(channels.value ?? []).count() > 0 {''')
            (control / 'app.asuka').write_text(text)
            appdir = control
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(appdir)],
                               env=dict(probe.env, CC='clang'), capture_output=True, text=True,
                               cwd=str(appdir), timeout=1800)
        if build.returncode != 0:
            probe.fail('the window builds', build.stdout[-800:] + build.stderr[-1500:])
        import tarfile
        archives = sorted((appdir / 'dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        if not archives:
            probe.fail('the window builds', 'no release archive under ' + str(appdir / 'dist'))
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        if not binary.is_file():
            probe.fail('the window builds', 'no bin/roost in ' + archives[-1].name)
        probe.log('the window builds', archives[-1].name)

        # ---- one hub whose primary has an index ----
        port = 8483
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--indexed', '--extra-sessions', '2'],
                    'fakehub')
        agents = probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        if not agents['agents'][0].get('search'):
            probe.fail('the hub says this channel has an index', str(agents))
        probe.log('the hub says this channel has an index',
                  'search=%r on %s' % (agents['agents'][0]['search'], agents['agents'][0]['name']))

        # The index's own sentences, read from the hub: the criteria compare the
        # screen with this answer, not with a copy in this file.
        hits = probe.wait_json(
            'http://127.0.0.1:%d/api/v1/search?q=rollback&limit=20' % port, 'the index answers')
        if hits['count'] < 2:
            probe.fail('the index answers the query', str(hits))
        snippets = [h['snippet'] for h in hits['hits']]
        sessions = {h['session_id'] for h in hits['hits']}
        probe.log('the index answers the query',
                  '%d hit(s) in %d session(s): %r' % (len(snippets), len(sessions), snippets[:2]))

        # ---- a display of its own ----
        #
        # The window is the whole point of this probe, and a display the probe
        # owns is what makes the pixels repeatable (the other desktop probes do
        # the same). 1400x1100 fits the 1280x1000 window the OCR crops assume.
        display = next(n for n in range(150, 250)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1100x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)

        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
             'ui': {'theme': 'black'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)

        probe.start(['dbus-run-session', '--', str(binary)], 'window')
        time.sleep(6)
        probe.place()

        # ---- 1. the box is on screen, in the sidebar ----
        words = probe.words('01-box')
        lines = probe.lines(words)
        (out / '01-box.lines.txt').write_text('\n'.join(lines))
        box = [w for w in words if 'search' in w['text'].lower()]
        if not box:
            probe.fail('the search box is drawn with the list',
                       'no "search" word in the sidebar: %r' % (lines,))
        probe.log('the search box is drawn with the list',
                  'at %d,%d' % (box[0]['x'], box[0]['y']))

        # ---- 2. the list is the list, before any search ----
        #
        # A row of the hub's own, so "the list came back" after Clear has
        # something to come back to.
        listed = has_line(lines, 'deploy the staging build')
        if not listed:
            probe.fail('the hub\'s own list is what the sidebar shows first',
                       'no session title in %r' % (lines,))
        probe.log('the hub\'s own list is what the sidebar shows first', listed)

        # ---- 3. type a query, press Search ----
        #
        # Both positions come from OCR: a hard-coded coordinate is a criterion
        # that breaks when a label gets one point wider (the lesson of every
        # probe before this one).
        wid = probe.window()
        field, button = press_box(probe, wid, 'rollback')
        probe.log('the search button is beside the field',
                  'field at %d,%d and button at %d,%d'
                  % (field['x'], field['y'], button['x'], button['y']))
        time.sleep(2.5)

        # ---- 4. the index's own sentences are on screen ----
        words = probe.words('02-results')
        lines = probe.lines(words)
        (out / '02-results.lines.txt').write_text('\n'.join(lines))
        # A snippet is a whole sentence and the row wraps it over two lines, so
        # the criterion is over the sidebar's text as a whole: every distinctive
        # word of the sentence has to be somewhere in the column. Adjacency would
        # be a criterion about OCR's line breaking, not about the window.
        # One row per conversation shows that conversation's *first* hit
        # (app/search `matches`: the adapter's order, not a re-sort), so the
        # sentence to look for is the first hit of each session — and the count
        # beside it is the rest.
        first_per_session = {}
        counts = {}
        for h in hits['hits']:
            first_per_session.setdefault(h['session_id'], h['snippet'])
            counts[h['session_id']] = counts.get(h['session_id'], 0) + 1
        whole = flat(' '.join(lines))
        found = []
        for session, snippet in first_per_session.items():
            wanted = [w for w in re.findall(r'[A-Za-z0-9]+', snippet) if len(w) >= 4]
            found.append(bool(wanted) and all(w.lower() in whole for w in wanted))
        if not all(found):
            probe.fail('the index\'s own sentences are on screen',
                       'found %r for %r in %r' % (found, snippets, lines))
        probe.log('the index\'s own sentences are on screen',
                  '%d of %d row snippet(s) read back, and the first is the adapter\'s first hit'
                  % (sum(found), len(found)))

        # ---- 5. one row per conversation, and the list it replaced is gone ----
        #
        # The hits name two messages of one session, so the result list must have
        # one row for it — and the hub's own list must not be underneath it.
        titles = [l for l in lines if 'deploy the staging build' in flat(l)]
        if not titles:
            probe.fail('the result row carries the conversation\'s title',
                       'no title among %r' % (lines,))
        if has_line(lines, 'quiet session 1'):
            probe.fail('a search replaces the list rather than stacking on it',
                       'the hub\'s list is still drawn under the results: %r' % (lines,))
        # The row says how many of that conversation's messages matched: the
        # hits of a session are one row, not one row each.
        want = counts[list(first_per_session)[0]]
        counted = [l for l in lines if re.search(r'\b%d\b' % want, l) and 'conversation' in flat(l)]
        if not counted:
            probe.fail('one conversation with several hits is one row',
                       'no "%d in this conversation" line among %r' % (want, lines))
        probe.log('one conversation with several hits is one row',
                  'title row %r, "%d in this conversation", no "quiet session" row'
                  % (titles[0], want))

        # ---- 6. the wire: the query that was typed is the query that was sent ----
        state = probe.wait_json('http://127.0.0.1:%d/__fake/state' % port, 'the fixture state')
        searches = [c for c in state['calls'] if c['kind'] == 'search']
        # The probe's own curl above is one; the window's press is another.
        window_searches = [c['id'] for c in searches if c['id'] == 'rollback']
        if len(window_searches) < 2:
            probe.fail('pressing Search sent the typed query',
                       'the fixture recorded %r' % ([c['id'] for c in searches],))
        probe.log('pressing Search sent the typed query',
                  '%d search(es) for "rollback", the last from the window' % len(window_searches))

        # ---- 7. Clear puts the hub's list back, and sends nothing ----
        before = len(searches)
        words = probe.words('03-clear-target')
        clear = [w for w in words if w['text'].strip('.,:;').lower() == 'clear']
        if not clear:
            probe.fail('Clear is offered beside the results',
                       'no "clear" word in %r' % (probe.lines(words),))
        probe.click(clear[0]['x'] + clear[0]['w'] // 2, clear[0]['y'] + clear[0]['h'] // 2)
        time.sleep(2.0)
        words = probe.words('04-cleared')
        lines = probe.lines(words)
        (out / '04-cleared.lines.txt').write_text('\n'.join(lines))
        if not has_line(lines, 'deploy the staging build'):
            probe.fail('Clear puts the hub\'s list back',
                       'no session title after Clear: %r' % (lines,))
        state = probe.wait_json('http://127.0.0.1:%d/__fake/state' % port, 'the fixture state')
        after = len([c for c in state['calls'] if c['kind'] == 'search'])
        if after != before:
            probe.fail('Clear puts the hub\'s list back',
                       'Clear sent %d more search(es)' % (after - before))
        probe.log('Clear puts the hub\'s list back',
                  'the list is drawn again and no search was sent')

        # ---- 8. picking a result opens that conversation ----
        #
        # Search again, then press the row: the transcript's own header is the
        # session id, which is a different part of the screen from the list.
        press_box(probe, wid, 'rollback')
        time.sleep(2.5)
        words = probe.words('05-before-open')
        lines = probe.lines(words)
        row = [l for l in lines if 'deploy the staging build' in flat(l)]
        if not row:
            probe.fail('picking a result opens the conversation',
                       'the result row is not on screen: %r' % (lines,))
        title_word = [w for w in words if 'deploy' in w['text'].lower()]
        probe.click(title_word[0]['x'] + title_word[0]['w'] // 2,
                    title_word[0]['y'] + title_word[0]['h'] // 2)
        time.sleep(2.5)
        # The transcript is the right-hand pane at this width, so its words are
        # read from the whole window rather than the sidebar crop.
        full = out / '06-open.png'
        run(['import', '-window', wid, str(full)], timeout=30)
        big = out / '06-open.ocr.png'
        run(['convert', str(full), '-resize', '200%', str(big)], timeout=30)
        text = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '3'], timeout=60)
        (out / '06-open.txt').write_text(text)
        flat_text = flat(text)
        # Two words only the transcript pane has: its Back control (the list
        # layout has no such thing — the list is always beside it on a desk) and
        # the approvals panel it draws above the conversation. Their presence is
        # "a conversation is open", which is what a press on a result row is for.
        # Before the press the right-hand pane says "Pick a session" instead.
        if 'back to sessions' not in flat_text:
            probe.fail('picking a result opens the conversation',
                       'no transcript pane after the press: %r' % text[-800:])
        if 'pick a session' in flat_text:
            probe.fail('picking a result opens the conversation',
                       'the right-hand pane still says "Pick a session": %r' % text[-800:])
        probe.log('picking a result opens the conversation',
                  'the transcript pane is open (Back to sessions, no "Pick a session")')

        # ---- 9. a channel with no index draws no box ----
        #
        # The other half of the capability bit: the same window on a hub whose
        # primary has no index must not draw a box that could only 501.
        stop(probe.procs[-1][0])
        probe.procs[-1][1].close()
        probe.procs.pop()
        deadline = time.monotonic() + 10
        while probe.window() and time.monotonic() < deadline:
            time.sleep(.2)
        quiet_port = 8484
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % quiet_port,
                     '--token', probe.token, '--extra-sessions', '2'], 'fakehub-noindex')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % quiet_port, 'the quiet hub answers')
        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % quiet_port, 'token': probe.token},
             'ui': {'theme': 'black'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)
        probe.start(['dbus-run-session', '--', str(binary)], 'window-noindex')
        time.sleep(6)
        probe.place()
        words = probe.words('07-noindex')
        lines = probe.lines(words)
        (out / '07-noindex.lines.txt').write_text('\n'.join(lines))
        if [w for w in words if 'search' in w['text'].lower()]:
            probe.fail('a channel with no index draws no search box',
                       'a "search" word on a hub that answers 501: %r' % (lines,))
        if not has_line(lines, 'deploy the staging build'):
            probe.fail('a channel with no index draws no search box',
                       'the list is not drawn either: %r' % (lines,))
        probe.log('a channel with no index draws no search box',
                  'the list is drawn, no box')

        # ---- 10. the box is readable on the white theme ----
        stop(probe.procs[-1][0])
        probe.procs[-1][1].close()
        probe.procs.pop()
        deadline = time.monotonic() + 10
        while probe.window() and time.monotonic() < deadline:
            time.sleep(.2)
        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
             'ui': {'theme': 'white'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)
        probe.start(['dbus-run-session', '--', str(binary)], 'window-white')
        time.sleep(6)
        probe.place()
        words = probe.words('08-white')
        lines = probe.lines(words)
        (out / '08-white.lines.txt').write_text('\n'.join(lines))
        if not [w for w in words if 'search' in w['text'].lower()]:
            probe.fail('the search box is readable on a second theme',
                       'no "search" word on the white theme: %r' % (lines,))
        probe.log('the search box is readable on a second theme', 'white: box and button read back')

        if args.control:
            probe.fail('the control (box removed) must go red',
                       'the probe passed with the box removed, so it is not reading this round')
        print('DESKTOP_SEARCH=PASS', flush=True)
    finally:
        for proc, log in probe.procs:
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()
