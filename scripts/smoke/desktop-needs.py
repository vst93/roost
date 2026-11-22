#!/usr/bin/env python3
"""U2: "needs you, first" — the rows a person has to act on are at the top of the
real window's list, under one line that says how many there are.

The round's claim (docs/M191-U2.md) is the first item of the experience axis
(docs/POSITIONING.md §1): a session that is blocked, or that the hub has a
pending request for, is drawn before the sessions that are merely recent.

A test can hold the ordering rule (app/needs.asuka has six cases for it), but not
the two things only a real window shows: the order the list actually draws, and
where the header sits relative to the rows it counts. So this probe starts the
*real* hub (`scripts/fakehub`: real routes, real bearer check, real SSE framing,
a scripted agent — the one backend that can hold an approval open on demand), a
real GTK window on it, and reads the sidebar back with OCR.

  1. the header says "2 need you", and it is above both waiting rows;
  2. those two rows come first, in the order the hub listed them — the blocked
     one and the one with a pending approval, not a re-sort by recency;
  3. the quiet row is last: a waiting row was not sorted under a busy one;
  4. each waiting row carries its own mark, so the fact survives scrolling away
     from the header;
  5. the same window on a hub with nothing waiting draws no header at all —
     the counterpart that proves the line is not always drawn.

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
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request


# The probe's own environment, set once the display exists: every xdotool and
# import call has to look at the same X server the window is on, and the shell's
# DISPLAY is not it (that one belongs to whoever is using the machine).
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
    def __init__(self, out, repo, asuka):
        self.out, self.repo, self.asuka = out, repo, asuka
        self.token = 'u2-' + str(os.getpid())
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
        # No inherited display: the probe starts its own Xvfb and points the
        # window, xdotool and import at it (see `a display of its own`).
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

    def window(self):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                  check=False).split()
        return ids[0] if ids else None

    # Taller than the 1000 points this probe used to ask for: since M218-U17 the
    # list is drawn in bands, so the quiet row sits under a second header and
    # fell below the fold (measured: `quiet session 1` was not read back at all).
    def place(self, width=1280, height=1400):
        """The real window's id, sized and moved: a fixed box to OCR in.

        `--onlyvisible` also lists GTK's 1x1 helper windows, and `windowsize` on
        one of those fails (measured: xdotool exit 1 on window 4194309). So the
        candidate is the window more than 100 points across.
        """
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
        # The sidebar's 12–13 point rows are below what a 1x pass resolves
        # (measured in M190-U1: the same words came back clean at 2x and not at
        # all at 1x).
        big = self.out / (name + '.ocr.png')
        run(['convert', str(path), '-resize', '200%', str(big)], timeout=30)
        text = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '3'], timeout=60)
        (self.out / (name + '.txt')).write_text(text)
        return path, text

    def sidebar_words(self, name):
        """OCR words with boxes in window pixels, sidebar only, top to bottom."""
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        crop = self.out / (name + '.crop.png')
        # x 0..380 is the list's column at this width (measured in M190-U1's
        # geometry pass: the sidebar's right edge is 368 at a 1280-point window).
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
    def lines(words):
        """OCR words grouped into the lines they were written on."""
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


def line_of(lines, needle):
    for i, line in enumerate(lines):
        if needle.lower() in line.lower():
            return i
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u2-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    global ENV
    ENV = probe.env
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        # The window, built from this working tree.
        build = subprocess.run([args.asuka, 'build', '-p', 'linux', str(repo / 'app')],
                               env=dict(probe.env, CC='clang'), capture_output=True, text=True,
                               cwd=str(repo / 'app'), timeout=1200)
        if build.returncode != 0:
            probe.fail('the window builds', (build.stdout[-800:] + build.stderr[-1500:]))
        import tarfile
        archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
        if not archives:
            probe.fail('the window builds', 'no release archive under app/dist/linux-amd64')
        with tarfile.open(archives[-1]) as tar:
            tar.extractall(out / 'unpacked', filter='data')
        binary = out / 'unpacked/roost/bin/roost'
        if not binary.is_file():
            probe.fail('the window builds', 'no bin/roost in ' + archives[-1].name)
        probe.log('the window builds', archives[-1].name)

        # ---- one hub with two waiting rows and one quiet row ----
        port = 8481
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2'], 'fakehub')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        # Two different reasons, both the hub's: the fixture's first row has
        # three requests waiting (an approval among them), and a quiet row is
        # pushed to `blocked` by the feed — the status word herdr's runtimes
        # publish while a pane waits on a human.
        probe.emit(port, {'what': 'status', 'session_id': 'fx-1-q2', 'status': 'blocked'})
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the list answers')
        statuses = {s['id']: s['status'] for s in sessions['sessions']}
        if statuses != {'fx-1': 'working', 'fx-1-q1': 'idle', 'fx-1-q2': 'blocked'}:
            probe.fail('the hub lists two waiting rows and one quiet one', str(statuses))
        requests = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port, 'the map answers')
        probe.log('the hub lists two waiting rows and one quiet one',
                  'statuses %r, %d pending request(s)' % (statuses, requests['count']))

        # ---- a display of its own, tall enough for the bands ----
        #
        # 1700 points, not the 1100 a 1400x1100 screen allows: since M218-U17
        # the list is drawn in bands, so the quiet row sits under a second
        # header and a shorter window cut it off (measured: `quiet session 1`
        # was not read back at all, and the probe failed on a window that was
        # drawing exactly what it should).
        display = next(n for n in range(150, 250)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1400x1700x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ENV['DISPLAY'] = ':{0}'.format(display)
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
        time.sleep(5)
        probe.place()

        words = probe.sidebar_words('list-waiting')
        lines = probe.lines(words)
        (out / 'list-waiting.lines.txt').write_text('\n'.join(lines))

        header = [l for l in lines if re.search(r'need you', l, re.I)]
        if not header:
            probe.fail('the header counts the waiting rows', 'no "need you" line in %r' % (lines,))
        if '2' not in header[0]:
            probe.fail('the header counts the waiting rows', 'header says %r' % (header[0],))
        probe.log('the header counts the waiting rows', header[0])

        # The order, from the fixture's own titles.
        at_header = line_of(lines, 'need you')
        at_quiet = line_of(lines, 'quiet session 1')
        at_blocked = line_of(lines, 'quiet session 2')
        at_busy = line_of(lines, 'deploy the staging build')
        if None in (at_header, at_quiet, at_blocked, at_busy):
            probe.fail('the waiting rows are first, in the hub\'s order',
                       'header %r quiet %r blocked %r busy %r in %r'
                       % (at_header, at_quiet, at_blocked, at_busy, lines))
        # fx-1 (a pending approval) and fx-1-q2 (blocked) are the waiting pair;
        # the hub listed fx-1 first, so the list keeps that order.
        if not (at_header < at_busy < at_blocked < at_quiet):
            probe.fail('the waiting rows are first, in the hub\'s order',
                       'header %d, deploy %d, blocked %d, quiet %d: %r'
                       % (at_header, at_busy, at_blocked, at_quiet, lines))
        probe.log('the waiting rows are first, in the hub\'s order',
                  'header %d < deploy %d < blocked %d < quiet %d'
                  % (at_header, at_busy, at_blocked, at_quiet))

        # The header says "2 need you"; a row's own chip says "needs you". The
        # two are different strings on purpose (the chip is one row's fact, the
        # header is the count), so the chip is counted by its own line.
        marks = [l for l in lines if re.search(r'needs\s+you', l, re.I)]
        if len(marks) != 2:
            probe.fail('each waiting row carries its own mark',
                       '%d mark(s) for a header and 2 waiting rows: %r' % (len(marks), lines))
        # The last mark is on the blocked row's card, above the quiet row's.
        at_quiet_row = line_of(lines, 'quiet session 1')
        last_mark = max(i for i, l in enumerate(lines) if re.search(r'needs\s*you', l, re.I))
        if not last_mark < at_quiet_row:
            probe.fail('each waiting row carries its own mark',
                       'a mark at %d is not above the quiet row at %d' % (last_mark, at_quiet_row))
        probe.log('each waiting row carries its own mark', '%d marks' % len(marks))

        # ---- a request that arrives now moves its row, with no Refresh ----
        #
        # The order above describes the moment the window opened. "Needs you,
        # first" is only true while the window stays open if a frame the hub
        # pushes moves the row: the window reads the feed (app/live.movesList)
        # and re-reads the list, so nothing here presses a button.
        probe.emit(port, {'what': 'status', 'session_id': 'fx-1-q1', 'status': 'blocked'})
        moved = None
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            time.sleep(1.0)
            live_lines = probe.lines(probe.sidebar_words('list-live'))
            (out / 'list-live.lines.txt').write_text('\n'.join(live_lines))
            header = [l for l in live_lines if re.search(r'need you', l, re.I)]
            if header and '3' in header[0]:
                moved = live_lines
                break
        if moved is None:
            probe.fail('a request that arrives moves its row without a Refresh',
                       'the header never counted 3: %r' % (live_lines,))
        at_third = line_of(moved, 'quiet session 1')
        at_header = line_of(moved, 'need you')
        if None in (at_header, at_third) or not at_header < at_third:
            probe.fail('a request that arrives moves its row without a Refresh',
                       'header %r quiet %r in %r' % (at_header, at_third, moved))
        probe.log('a request that arrives moves its row without a Refresh',
                  'header now says %r' % ([l for l in moved if 'need you' in l][0],))

        # ---- the same list in the other two themes ----
        #
        # The header is a `blocked`-coloured glyph and a `text`-coloured line; the
        # chip is `blocked` on a card. A palette where either falls under the
        # card's own fill would hide the one thing this round adds, so the list is
        # read back in white and gray as well (the UI contract's three themes).
        for theme_id in ('white', 'gray'):
            stop(probe.procs[-1][0])
            probe.procs[-1][1].close()
            probe.procs.pop()
            deadline = time.monotonic() + 10
            while probe.window() and time.monotonic() < deadline:
                time.sleep(.2)
            (out / 'config/roost/settings.json').write_text(json.dumps(
                {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
                 'ui': {'theme': theme_id}}))
            os.chmod(out / 'config/roost/settings.json', 0o600)
            probe.start(['dbus-run-session', '--', str(binary)], 'window-' + theme_id)
            time.sleep(5)
            probe.place()
            themed = probe.lines(probe.sidebar_words('list-' + theme_id))
            (out / ('list-' + theme_id + '.lines.txt')).write_text('\n'.join(themed))
            head = [l for l in themed if re.search(r'need you', l, re.I)]
            if not head:
                probe.fail('the header and the chips are readable in all three themes',
                           'no header in the %s theme: %r' % (theme_id, themed))
            # The count the header states and the chips on the rows are the same
            # fact said twice: the hub has moved on since the first screenshot
            # (the live frame above blocked a third row), so the number is read
            # from the header rather than hard-coded.
            want = int(re.search(r'(\d+)\s*need you', head[0], re.I).group(1))
            chips = len([l for l in themed if re.search(r'needs\s+you', l, re.I)])
            if chips != want:
                probe.fail('the header and the chips are readable in all three themes',
                           '%d chip(s) for a header saying %d in the %s theme: %r'
                           % (chips, want, theme_id, themed))
        probe.log('the header and the chips are readable in all three themes', 'black, white, gray')

        # ---- the same window on a hub with nothing waiting ----
        stop(probe.procs[-1][0])
        probe.procs[-1][1].close()
        probe.procs.pop()
        deadline = time.monotonic() + 10
        while probe.window() and time.monotonic() < deadline:
            time.sleep(.2)

        quiet_port = 8482
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % quiet_port,
                     '--token', probe.token, '--extra-sessions', '2', '--no-pending'],
                    'fakehub-quiet')
        quiet_sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % quiet_port,
                                        'the quiet hub answers')
        quiet_requests = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % quiet_port,
                                        'the quiet map answers')
        if quiet_requests['count'] != 0:
            probe.fail('a hub with nothing waiting draws no header',
                       '%d pending request(s)' % quiet_requests['count'])
        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % quiet_port, 'token': probe.token},
             'ui': {'theme': 'black'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)
        probe.start(['dbus-run-session', '--', str(binary)], 'window-quiet')
        time.sleep(5)
        probe.place()
        quiet_words = probe.sidebar_words('list-quiet')
        quiet_lines = probe.lines(quiet_words)
        (out / 'list-quiet.lines.txt').write_text('\n'.join(quiet_lines))
        if any(re.search(r'need you', l, re.I) for l in quiet_lines):
            probe.fail('a hub with nothing waiting draws no header',
                       'a header is on screen: %r' % (quiet_lines,))
        # The rows are all there — the header is absent because nothing waits,
        # not because the list failed to load.
        for title in ('deploy the staging build', 'quiet session 1', 'quiet session 2'):
            if line_of(quiet_lines, title) is None:
                probe.fail('a hub with nothing waiting draws no header',
                           '%r is not on screen: %r' % (title, quiet_lines))
        probe.log('a hub with nothing waiting draws no header',
                  '%d rows, 0 waiting' % len(quiet_sessions['sessions']))

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
        print('U2=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()
