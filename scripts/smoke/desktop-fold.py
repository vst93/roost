#!/usr/bin/env python3
"""U18: a band's header holds its rows — and the band that wants a person never folds.

The round's claim (M219-U18) is that the three bands a person may be done reading
(`working` / `done` / `unknown`) fold when their header is pressed, that the header
stays on screen and keeps counting the rows it is holding, and that the `needs`
band is a label rather than a control — the one band that must not be one press
away from being hidden.

`app/needs.asuka` holds the rule (`foldable` / `folded` / `foldToggle` /
`drawnSections`) with five cases, and `app/app.asuka` holds a mounted-list test.
What only a real window can say is what this probe reads back: that the header is
actually pressable there, that pressing it takes those rows off the glass, and
that the rows that need a person survive every fold.

The probe starts the *real* hub (`scripts/fakehub`: real routes, real bearer check,
real SSE framing, a scripted agent), sizes a real GTK window on it, presses with
xdotool, and reads the sidebar back with OCR.

  1. the window builds, from this working tree's `app/`;
  2. the hub lists three rows in three bands, each header carrying its count;
  3. a press on "1 done" takes the finished row off the screen;
  4. that header is still on screen, still saying "1 done" — a folded band that
     read "0 done" would be lying about the list;
  5. the rows that want a person are untouched by that press: the waiting row and
     the service's own request are still there;
  6. the same press brings the finished row back (it is one band's state, not a mode);
  7. the unknown band folds too, and folding it leaves the waiting row alone;
  8. the needs header itself does nothing when pressed: the waiting row stays;
  9. the folds read and work the same in the white and gray themes;
 10. `--control` rebuilds a copy of `app/` with the `band.open` guard removed and
     expects criterion 3 to go red — the criteria read this round's work.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture's own state is loopback-only.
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
import tarfile
import tempfile
import time
import urllib.request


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


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


class Probe:
    def __init__(self, out, repo, asuka):
        self.out, self.repo, self.asuka = out, repo, asuka
        self.token = 'u18-' + str(os.getpid())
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
        self.env.pop('DISPLAY', None)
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

    def start(self, argv, name, env=None):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=env or self.env, stdout=log, stderr=log,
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

    def emit(self, port, body):
        request = urllib.request.Request('http://127.0.0.1:%d/__fake/emit' % port,
                                         data=json.dumps(body).encode(),
                                         headers={'Content-Type': 'application/json'})
        with urllib.request.urlopen(request, timeout=5) as r:
            return json.loads(r.read().decode())

    # ---- the window ----

    def window(self):
        """The window, by size rather than by search order.

        GTK opens a tooltip as its own X window in the same application, and
        `xdotool search --name '^roost$'` finds it too — measured in this probe's
        first run, where a press left the tooltip "expand this group" on screen
        and the screenshot was of the tooltip, not of the list. The window is
        the widest of them.
        """
        return self.biggest()

    def biggest(self):
        best, best_width = None, 0
        for wid in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                       check=False).split():
            geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False)
            values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
            width = int(values.get('WIDTH', '0'))
            if width > best_width:
                best, best_width = wid, width
        return best

    def place(self, width=1280, height=1400):
        """Size and move the real window — only the real one (see `biggest`)."""
        wid = self.biggest()
        if wid is None:
            return None
        run(['xdotool', 'windowsize', wid, str(width), str(height)], check=False)
        run(['xdotool', 'windowmove', wid, '20', '20'], check=False)
        run(['xdotool', 'windowactivate', '--sync', wid], check=False)
        time.sleep(1.2)
        return wid

    def origin(self):
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', self.window()]).strip()
        values = dict(l.split('=', 1) for l in geometry.splitlines() if '=' in l)
        return int(values['X']), int(values['Y'])

    def sidebar_words(self, name):
        """OCR words with boxes in window pixels, sidebar only, top to bottom."""
        wid = self.window()
        if not wid:
            self.fail('the window is on screen', 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        crop = self.out / (name + '.crop.png')
        # x 0..380 is the list's column at this width (the sidebar's right edge is
        # 368 at a 1280-point window, measured in M190-U1's geometry pass).
        run(['convert', str(path), '-crop', '380x1400+0+0', '+repage', '-resize', '300%', str(crop)],
            timeout=60)
        raw = run(['tesseract', str(crop), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'], timeout=60)
        words = []
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text:
                continue
            words.append({'text': text,
                          'x': int(row['left']) // 3,
                          'y': int(row['top']) // 3,
                          'w': max(1, int(row['width']) // 3),
                          'h': max(1, int(row['height']) // 3)})
        words.sort(key=lambda w: (w['y'], w['x']))
        (self.out / (name + '.rows.json')).write_text(json.dumps(words, indent=2))
        return words

    @staticmethod
    def spans(words):
        """The sidebar as lines, each with its own box (`lines` is their text)."""
        out, current, last_y = [], [], None
        for w in words:
            if last_y is not None and abs(w['y'] - last_y) > 12:
                out.append(current)
                current = []
            current.append(w)
            last_y = w['y']
        if current:
            out.append(current)
        return [{'text': ' '.join(w['text'] for w in line),
                 'y': min(w['y'] for w in line),
                 'h': max(w['h'] for w in line)} for line in out]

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

    def press(self, x, y, then=1.8):
        ox, oy = self.origin()
        run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
        time.sleep(then)
        # Off the window before the screenshot: a header the pointer is still
        # over shows its tooltip, and the tooltip is a window of its own that
        # lands on top of the list this probe is reading.
        run(['xdotool', 'mousemove', '1395', '4'])
        time.sleep(.8)


def line_of(lines, needle):
    for i, line in enumerate(lines):
        if needle.lower() in line.lower():
            return i
    return None


def header_of(lines, *words):
    """The index of the band header that carries all of `words`.

    Both halves are needed: "done" alone is also a row's own status word, and
    "working" is also in the new-conversation form's help text. A header starts
    with its count after whatever the glyph's box came back as ("() 1needs you")
    and is a short line.
    """
    for i, line in enumerate(lines):
        low = line.lower()
        if not all(w.lower() in low for w in words):
            continue
        if not re.match(r'^[^A-Za-z0-9]*\d', line):
            continue
        if len(line.split()) > 8:
            continue
        return i
    return None


def header_box(spans, index):
    """The clickable box of the band header drawn on `spans[index]`.

    The header is a full-width row whose visible parts are a glyph, a count and
    the band's words, so any point on that line is inside it. The line's own box
    comes from the grouping that made the line — looking the words up by text
    again is what this probe did in its second run, where `@` also appears on the
    waiting row's `@ needs you` chip and the press landed one band too high.
    """
    return None if index is None else spans[index]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--control', action='store_true',
                        help='drop the `band.open` guard in a copy of app/ and expect the fold '
                             'criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u18-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    global ENV
    ENV = probe.env
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            marker = 'if band.open { for s in band.rows'
            if marker not in text:
                probe.fail('the control can be built', 'the fold guard is not where it was')
            # The guard this round added, removed: a folded band draws its rows
            # anyway, so criterion 3 (the rows go away) goes red while the
            # headers themselves stay exactly as drawn.
            (control / 'app.asuka').write_text(text.replace(marker, 'if true { for s in band.rows'))
            appdir = control
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(appdir)],
                               env=dict(probe.env, CC='clang'), capture_output=True, text=True,
                               cwd=str(appdir), timeout=1800)
        if build.returncode != 0:
            probe.fail('the window builds', build.stdout[-800:] + build.stderr[-1500:])
        archives = sorted((appdir / 'dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        if not archives:
            probe.fail('the window builds', 'no release archive under ' + str(appdir / 'dist'))
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        if not binary.is_file():
            probe.fail('the window builds', 'no bin/roost in ' + archives[-1].name)
        probe.log('the window builds', archives[-1].name)

        # ---- the hub: three rows in three bands ----
        #
        # The fixture's primary session is `working` and has requests pending, so
        # it lands in the needs band; its two companions start idle (unknown
        # band), and the probe pushes one of them to `done` through the fixture's
        # own feed. That gives all three drawable bands here — and the two that
        # fold.
        port = free_port()
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2'], 'fakehub')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        probe.emit(port, {'what': 'status', 'session_id': 'fx-1-q2', 'status': 'done'})
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the list answers')
        titles = {s['id']: s['title'] for s in sessions['sessions']}
        statuses = {s['id']: s['status'] for s in sessions['sessions']}
        requests = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port, 'the map answers')
        if statuses != {'fx-1': 'working', 'fx-1-q1': 'idle', 'fx-1-q2': 'done'}:
            probe.fail('the hub lists three rows in three bands', str(statuses))
        if requests['count'] < 1:
            probe.fail('the hub lists three rows in three bands',
                       'no pending request, so nothing would be in the needs band')
        probe.log('the hub lists three rows in three bands',
                  'statuses %r, %d pending request(s)' % (statuses, requests['count']))

        # ---- a display of its own ----
        display = next(n for n in range(150, 250)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1500x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)

        def open_window(theme_id):
            (out / 'config/roost/settings.json').write_text(json.dumps(
                {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
                 'ui': {'theme': theme_id}}))
            os.chmod(out / 'config/roost/settings.json', 0o600)
            probe.start(['dbus-run-session', '--', str(binary)], 'window-' + theme_id)
            time.sleep(5)
            probe.place()

        def read(name):
            words = probe.sidebar_words(name)
            lines = probe.lines(words)
            spans = probe.spans(words)
            (out / (name + '.lines.txt')).write_text('\n'.join(lines))
            return words, lines, spans

        def close_window():
            stop(probe.procs[-1][0])
            probe.procs[-1][1].close()
            probe.procs.pop()
            deadline = time.monotonic() + 10
            while probe.window() and time.monotonic() < deadline:
                time.sleep(.2)

        open_window('black')
        words, lines, spans = read('fold-before')
        print('--- sidebar, nothing folded ---\n' + '\n'.join(lines), flush=True)

        at_needs = header_of(lines, 'needs', 'you')
        at_done = header_of(lines, 'done')
        at_unknown = header_of(lines, 'idle', 'unknown')
        at_busy = line_of(lines, titles['fx-1'])
        at_done_row = line_of(lines, titles['fx-1-q2'])
        at_idle_row = line_of(lines, titles['fx-1-q1'])
        if None in (at_needs, at_done, at_unknown):
            probe.fail('the hub lists three rows in three bands',
                       'headers needs %r done %r unknown %r in %r'
                       % (at_needs, at_done, at_unknown, lines))
        if None in (at_busy, at_done_row, at_idle_row):
            probe.fail('the hub lists three rows in three bands',
                       'rows %r / %r / %r in %r' % (titles['fx-1'], titles['fx-1-q2'],
                                                    titles['fx-1-q1'], lines))
        if not (at_needs < at_busy < at_done < at_done_row < at_unknown < at_idle_row):
            probe.fail('the hub lists three rows in three bands',
                       'the bands and their rows are not in the fixed order: %r' % (lines,))
        probe.log('the hub lists three rows in three bands',
                  'needs %d < %d, done %d < %d, unknown %d < %d'
                  % (at_needs, at_busy, at_done, at_done_row, at_unknown, at_idle_row))

        # ---- press "1 done": its rows go away, its header stays ----
        box = header_box(spans, at_done)
        if box is None:
            probe.fail('a press on the done header puts its rows away',
                       'no words on the done header: %r' % (lines[at_done],))
        probe.press(180, box['y'] + box['h'] // 2)
        words, lines, spans = read('fold-done')
        print('--- sidebar, done folded ---\n' + '\n'.join(lines), flush=True)
        if line_of(lines, titles['fx-1-q2']) is not None:
            probe.fail('a press on the done header puts its rows away',
                       '%r is still on screen: %r' % (titles['fx-1-q2'], lines))
        probe.log('a press on the done header puts its rows away',
                  '%r left the screen' % titles['fx-1-q2'])

        at_done_after = header_of(lines, 'done')
        if at_done_after is None or '1' not in lines[at_done_after]:
            probe.fail('the folded band still says how many rows it is holding',
                       'the header is %r in %r' % (at_done_after, lines))
        probe.log('the folded band still says how many rows it is holding', lines[at_done_after])

        if line_of(lines, titles['fx-1']) is None or line_of(lines, 'make deploy-staging') is None:
            probe.fail('folding done leaves the rows that want a person alone',
                       'the waiting row or its request is gone: %r' % (lines,))
        probe.log('folding done leaves the rows that want a person alone',
                  'the waiting row and its request are still on screen')

        # ---- the same press brings them back ----
        at_done = header_of(lines, 'done')
        box = header_box(spans, at_done)
        probe.press(180, box['y'] + box['h'] // 2)
        words, lines, spans = read('fold-done-again')
        print('--- sidebar, done unfolded ---\n' + '\n'.join(lines), flush=True)
        if line_of(lines, titles['fx-1-q2']) is None:
            probe.fail('the same press brings the finished row back',
                       '%r is not on screen: %r' % (titles['fx-1-q2'], lines))
        if line_of(lines, titles['fx-1']) is None:
            probe.fail('the same press brings the finished row back',
                       'the waiting row went away instead: %r' % (lines,))
        probe.log('the same press brings the finished row back',
                  '%r is back, one press, one band' % titles['fx-1-q2'])

        # ---- the unknown band folds too ----
        at_unknown = header_of(lines, 'idle', 'unknown')
        if at_unknown is None:
            probe.fail('the unknown band folds and leaves the waiting row alone',
                       'no unknown header in %r' % (lines,))
        box = header_box(spans, at_unknown)
        probe.press(180, box['y'] + box['h'] // 2)
        words, lines, spans = read('fold-unknown')
        print('--- sidebar, unknown folded ---\n' + '\n'.join(lines), flush=True)
        if line_of(lines, titles['fx-1-q1']) is not None:
            probe.fail('the unknown band folds and leaves the waiting row alone',
                       '%r is still on screen: %r' % (titles['fx-1-q1'], lines))
        if line_of(lines, titles['fx-1']) is None or line_of(lines, titles['fx-1-q2']) is None:
            probe.fail('the unknown band folds and leaves the waiting row alone',
                       'another band went away too: %r' % (lines,))
        probe.log('the unknown band folds and leaves the waiting row alone',
                  '%r left, the waiting and finished rows stayed' % titles['fx-1-q1'])

        # ---- the needs header is a label, not a control ----
        at_needs = header_of(lines, 'needs', 'you')
        if at_needs is None:
            probe.fail('the needs header does nothing when pressed',
                       'no needs header in %r' % (lines,))
        box = header_box(spans, at_needs)
        probe.press(180, box['y'] + box['h'] // 2)
        words, lines, spans = read('fold-needs')
        print('--- sidebar, after a press on needs ---\n' + '\n'.join(lines), flush=True)
        if header_of(lines, 'needs', 'you') is None or line_of(lines, titles['fx-1']) is None:
            probe.fail('the needs header does nothing when pressed',
                       'a press on the needs header changed the list: %r' % (lines,))
        probe.log('the needs header does nothing when pressed',
                  'the waiting row and its header are both still there')

        # ---- the folds read the same in the white and gray themes ----
        for theme_id in ('white', 'gray'):
            close_window()
            open_window(theme_id)
            words, lines, spans = read('fold-' + theme_id + '-before')
            at_done = header_of(lines, 'done')
            at_busy = line_of(lines, titles['fx-1'])
            if at_done is None or line_of(lines, titles['fx-1-q2']) is None:
                probe.fail('the folds work in the %s theme' % theme_id,
                           'no done band to fold: %r' % (lines,))
            box = header_box(spans, at_done)
            probe.press(180, box['y'] + box['h'] // 2)
            words, lines, spans = read('fold-' + theme_id + '-after')
            (out / ('fold-' + theme_id + '-after.lines.txt')).write_text('\n'.join(lines))
            if line_of(lines, titles['fx-1-q2']) is not None:
                probe.fail('the folds work in the %s theme' % theme_id,
                           'the row is still on screen after the press: %r' % (lines,))
            if header_of(lines, 'done') is None or at_busy is None or \
                    line_of(lines, titles['fx-1']) is None:
                probe.fail('the folds work in the %s theme' % theme_id,
                           'the header or the waiting row is gone: %r' % (lines,))
        probe.log('the folds work in the white and gray themes',
                  'done folds in both, the header and the waiting row stay')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
        print('U18=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()
