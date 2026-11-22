#!/usr/bin/env python3
"""U19: the fold a person made is still folded tomorrow.

The claim (M220-U19) is that the list's fold set lives in the settings file, not
in the window: `ui.folds` is written when a header is pressed, read when the list
mounts, and a file that names a band this window refuses (`needs`) or a band no
window has (`archived`) folds only what it may.

`app/needs.asuka` holds the rule (`foldOrder` / `parseFolds` / `encodeFolds`) with
two cases, `app/app.asuka` holds three mounted tests, and `app/config` holds the
`ui.folds` member with its own case. What only a real window can say is the round
trip through the disk: that a press writes the file, that the *next* window — a
second process, same config directory, nobody pressing anything — opens with that
band closed, and that unfolding writes the empty set back.

The probe starts the *real* hub (`scripts/fakehub`), sizes a real GTK window on
it, presses with xdotool, reads the sidebar back with OCR, and reads
`settings.json` itself.

  1. the window builds from this working tree's `app/`;
  2. a press on the done header writes `"folds": "done"` into settings.json;
  3. a second window on that same file opens with the band already folded: the
     row is gone, the header still counts it, the waiting row is untouched;
  4. unfolding writes the empty set back, and a third window opens with the row
     back — the file is the state, in both directions;
  5. a hand-written file naming `needs` (and a band no window has) folds only the
     band it may: the rows that want a person stay on screen;
  6. a file that is not JSON still opens a working window (the hub comes from
     `ROOST_HUB_URL`), with everything open and the file left exactly as it was:
     a typo is reported, never silently replaced;
  7. `--control` rebuilds a copy of `app/` whose list starts from the empty fold
     set instead of the file, and expects criterion 3 to go red.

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
    """The index of the band header carrying all of `words`.

    Both halves are needed: "done" alone is also a row's own status word, and a
    header starts with its count after whatever the glyph's box came back as
    ("() 1done").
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
    """The clickable box of the header drawn on `spans[index]`.

    The header is a full-width row whose visible parts are a glyph, a count and
    the band's words, so any point on that line is inside it — and the line's own
    box comes from the grouping that made the line, not from looking the words up
    by text again (M219-U18's second run landed one band too high that way).
    """
    return None if index is None else spans[index]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--control', action='store_true',
                        help='start the list from the empty fold set instead of the file and '
                             'expect criterion 3 to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u19-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    global ENV
    ENV = probe.env
    settings = out / 'config/roost/settings.json'
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            marker = 'state folds: [string] = parseFolds(saved)'
            if marker not in text:
                probe.fail('the control can be built',
                           'the file-read initializer is not where it was')
            # The one line this round added, reverted: the list starts from the
            # empty set, so a fold cannot survive a window restart and criterion 3
            # goes red while the press and the write still work.
            (control / 'app.asuka').write_text(text.replace(marker, 'state folds: [string] = []'))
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
        # Same fixture as M219-U18's fold probe: the primary session is `working`
        # with a pending approval (so it lands in the needs band), its two
        # companions start idle, and one of them is pushed to `done` through the
        # fixture's own feed. That gives a band that folds and rows that must not.
        port = free_port()
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2'], 'fakehub')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        probe.emit(port, {'what': 'status', 'session_id': 'fx-1-q2', 'status': 'done'})
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the list answers')
        titles = {s['id']: s['title'] for s in sessions['sessions']}
        statuses = {s['id']: s['status'] for s in sessions['sessions']}
        requests = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port, 'the map answers')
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

        def write_settings(folds=None, raw=None):
            """The file the app reads as it opens. `raw` is written verbatim."""
            settings.parent.mkdir(parents=True, exist_ok=True)
            if raw is not None:
                settings.write_text(raw)
            else:
                doc = {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
                       'ui': {'theme': 'black'}}
                if folds is not None:
                    doc['ui']['folds'] = folds
                settings.write_text(json.dumps(doc))
            os.chmod(settings, 0o600)

        def folds_on_disk(deadline=8.0):
            """`ui.folds` as the app wrote it; ValueError when it stays unreadable."""
            end = time.monotonic() + deadline
            last = ''
            while time.monotonic() < end:
                try:
                    doc = json.loads(settings.read_text())
                    return doc.get('ui', {}).get('folds', None)
                except Exception as e:      # the file is being rewritten right now
                    last = str(e)
                    time.sleep(.2)
            raise ValueError('settings.json unreadable for %.1fs: %s' % (deadline, last))

        def open_window(name, env=None):
            probe.start(['dbus-run-session', '--', str(binary)], 'window-' + name, env=env)
            time.sleep(5)
            probe.place()

        def read(name):
            words = probe.sidebar_words(name)
            lines = probe.lines(words)
            spans = probe.spans(words)
            (out / (name + '.lines.txt')).write_text('\n'.join(lines))
            print('--- sidebar: %s ---\n%s' % (name, '\n'.join(lines)), flush=True)
            return words, lines, spans

        def close_window():
            stop(probe.procs[-1][0])
            probe.procs[-1][1].close()
            probe.procs.pop()
            deadline = time.monotonic() + 10
            while probe.window() and time.monotonic() < deadline:
                time.sleep(.2)

        # ---- 1. a fresh window: press done, and read the file back ----
        write_settings(folds=None)
        open_window('fresh')
        words, lines, spans = read('fresh')
        at_done = header_of(lines, 'done')
        if at_done is None or line_of(lines, titles['fx-1-q2']) is None:
            probe.fail('nothing is folded before anyone asks',
                       'done header %r in %r' % (at_done, lines))
        box = header_box(spans, at_done)
        probe.press(180, box['y'] + box['h'] // 2)
        try:
            written = folds_on_disk()
        except ValueError as e:
            probe.fail('a press on the done header is written to settings.json', str(e))
        if written != 'done':
            probe.fail('a press on the done header is written to settings.json',
                       'ui.folds is %r, not "done"' % (written,))
        probe.log('a press on the done header is written to settings.json',
                  'ui.folds = %r' % (written,))

        # ---- 2. a second window on the same file: already folded ----
        close_window()
        open_window('second')
        words, lines, spans = read('second')
        gone = line_of(lines, titles['fx-1-q2']) is None
        at_done = header_of(lines, 'done')
        waiting = line_of(lines, titles['fx-1']) is not None
        at_request = line_of(lines, 'make deploy-staging') is not None
        if args.control:
            if gone:
                probe.fail('the control is red',
                           'the fold survived a restart with the file read removed: %r' % (lines,))
            probe.log('the control is red (criterion 3, expected)',
                      'the second window opened with %r on screen' % titles['fx-1-q2'])
            (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
            print('screenshots in ' + str(out), flush=True)
            print('U19=CONTROL-RED %d checks' % len(probe.results), flush=True)
            return
        if not gone:
            probe.fail('the next window opens with that band already folded',
                       '%r is still on screen: %r' % (titles['fx-1-q2'], lines))
        if at_done is None or '1' not in lines[at_done]:
            probe.fail('the next window opens with that band already folded',
                       'the folded header is %r in %r' % (at_done, lines))
        if not waiting or not at_request:
            probe.fail('the next window opens with that band already folded',
                       'the rows that want a person are missing: %r' % (lines,))
        probe.log('the next window opens with that band already folded',
                  '%r is gone, header %r, the waiting row and its request still there'
                  % (titles['fx-1-q2'], lines[at_done]))

        # ---- 3. unfolding is written too, and the next window agrees ----
        box = header_box(spans, at_done)
        probe.press(180, box['y'] + box['h'] // 2)
        try:
            written = folds_on_disk()
        except ValueError as e:
            probe.fail('unfolding is written too', str(e))
        if written != '':
            probe.fail('unfolding is written too', 'ui.folds is %r, not ""' % (written,))
        probe.log('unfolding is written too', 'ui.folds = ""')
        close_window()
        open_window('third')
        words, lines, spans = read('third')
        if line_of(lines, titles['fx-1-q2']) is None:
            probe.fail('the third window is open again',
                       '%r is still folded a window later: %r' % (titles['fx-1-q2'], lines))
        if header_of(lines, 'done') is None:
            probe.fail('the third window is open again', 'no done header in %r' % (lines,))
        probe.log('the third window is open again', '%r is back' % titles['fx-1-q2'])

        # ---- 4. a hand-written file: needs and a band no window has ----
        close_window()
        write_settings(folds='needs, archived , done')
        open_window('handwritten')
        words, lines, spans = read('handwritten')
        if line_of(lines, titles['fx-1-q2']) is not None:
            probe.fail('a file that names needs does not hide the rows that want a person',
                       'the done band is not folded: %r' % (lines,))
        if line_of(lines, titles['fx-1']) is None or line_of(lines, 'make deploy-staging') is None:
            probe.fail('a file that names needs does not hide the rows that want a person',
                       'the waiting row or its request is gone: %r' % (lines,))
        probe.log('a file that names needs does not hide the rows that want a person',
                  'done folded, the waiting row and its request are on screen')

        # ---- 5. a file that is not JSON ----
        #
        # The window needs a hub from somewhere, and a file it cannot parse is not
        # a hub: this one comes from the runtime's own `ROOST_HUB_URL` (the first
        # run / script path app.asuka's `draftURL` already supports), so the list
        # still has rows and the criterion is about the folds, not about the form.
        close_window()
        write_settings(raw='{not json')
        open_window('broken', env=dict(probe.env,
                                      ROOST_HUB_URL='http://127.0.0.1:%d' % port,
                                      ROOST_HUB_TOKEN=probe.token))
        words, lines, spans = read('broken')
        missing = [t for t in (titles['fx-1'], titles['fx-1-q2'], titles['fx-1-q1'])
                   if line_of(lines, t) is None]
        if missing:
            probe.fail('a file that is not JSON opens the window with everything open',
                       '%r missing: %r' % (missing, lines))
        # And the typo is not quietly replaced by a new document: the next window
        # must face the same problem the last one reported.
        if settings.read_text() != '{not json':
            probe.fail('a file that is not JSON opens the window with everything open',
                       'the file was rewritten: %r' % (settings.read_text(),))
        probe.log('a file that is not JSON opens the window with everything open',
                  'all three rows are on screen and the file is untouched')

        (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
        print('screenshots in ' + str(out), flush=True)
        print('U19=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()
