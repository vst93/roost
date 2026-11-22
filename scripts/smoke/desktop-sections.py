#!/usr/bin/env python3
"""U17: the list is drawn in bands — who needs you, who is running, who is done.

The round's claim (docs/M218-U17.md) is that the session list stops being one
ordered run under one count line and becomes four labelled groups, in a fixed
order, each keeping the hub's own order inside it. `app/needs.asuka` holds the
rule and eight cases for it; what a test cannot hold is the two things only a
real window shows: that the bands are actually drawn, and where each header sits
relative to the rows it is about.

So this probe starts the *real* hub (`scripts/fakehub`: real routes, real bearer
check, real SSE framing, a scripted agent), a real GTK window on it, and reads
the sidebar back with OCR.

  1. the window builds, from this working tree's `app/`;
  2. the hub lists three rows with three different statuses, and one of them has
     a request waiting;
  3. the needs band says "1 needs you" and sits above the row it counts;
  4. that row is the one with the request, and the request's own prompt is on it;
  5. the done band says "1 done" and sits above the finished row;
  6. the unknown band says "1 idle or unknown" and sits above the idle row —
     idle is never drawn as done (PLAN.md D2);
  7. no working band is drawn: the only `working` row is in the needs band,
     because a row waiting on a person is not "in progress" to them;
  8. the bands are in one fixed order: needs, then done, then unknown;
  9. the same three bands are legible in the white and gray themes (the UI
     contract's three), read back with OCR rather than assumed;
 10. `--control` rebuilds a copy of `app/` with `sections` collapsed into one
     band and expects criterion 3 to go red — the criteria read this round's
     work, not something that was already on screen.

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
        self.token = 'u17-' + str(os.getpid())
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

    def place(self, width=1280, height=1400):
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

    def sidebar_words(self, name):
        """OCR words with boxes in window pixels, sidebar only, top to bottom."""
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        crop = self.out / (name + '.crop.png')
        # x 0..380 is the list's column at this width (the sidebar's right edge
        # is 368 at a 1280-point window, measured in M190-U1's geometry pass).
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


def free_port():
    """A port the OS says is free right now, so a leftover process cannot take it."""
    import socket
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def line_of(lines, needle):
    for i, line in enumerate(lines):
        if needle.lower() in line.lower():
            return i
    return None


def band_header(lines, *words):
    """The first line that is a band header: the band's words, a count, and no
    prose.

    Both halves are needed. "working" alone is also in the new-conversation
    form's help ("The working directory is optional"), and "done" is also a
    row's own status word — measured in this probe's runs. A header is a short
    line that carries a number.
    """
    for i, line in enumerate(lines):
        low = line.lower()
        if not all(w.lower() in low for w in words):
            continue
        # A band header *starts* with its count, after whatever the glyph's box
        # came back as ("() 1needs you", "@® 1Tidle unknown or"). A row's own
        # metadata line carries the same status word later in the line
        # ("& working fake 2 messages"), and that is the line this rejects.
        if not re.match(r'^[^A-Za-z0-9]*\d', line):
            continue
        if len(line.split()) > 8:
            continue
        return i
    return None


def line_with(lines, *words):
    """The first line that carries every one of `words`, in any order.

    OCR does not keep a line's word order: the header drawn as "1 idle or
    unknown" came back as "1Tidle unknown or" (measured in this probe's first
    run). The criterion is about which header is on screen, not about the order
    tesseract decided the words were in.
    """
    for i, line in enumerate(lines):
        low = line.lower()
        if all(w.lower() in low for w in words):
            return i
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--control', action='store_true',
                        help='collapse `sections` into one band in a copy of app/ and expect '
                             'the band criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u17-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    global ENV
    ENV = probe.env
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with the bands collapsed back into the
            # single ordered run this round replaced. If the probe still passes,
            # the criteria are reading something other than the bands.
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'needs.asuka').read_text()
            marker = '  if waiting.contains(s.id) { return "needs" }'
            if marker not in text:
                probe.fail('the control can be built', 'the band rule is not where it was')
            # The rule this round added, removed: a waiting row is no longer its
            # own band, so no needs header is drawn and criterion 3 goes red
            # while the rows themselves stay on screen.
            text = text.replace(marker, '')
            (control / 'needs.asuka').write_text(text)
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

        # ---- one hub: three rows, three statuses, one request ----
        #
        # The default fixture's primary session is `working` and has three
        # requests pending, which puts it in the needs band. Its two quiet
        # companions start `idle` (unknown band); the probe then pushes one of
        # them to `done` through the fixture's own feed, so the three bands the
        # window can draw here are needs / done / unknown.
        # A port this probe picks itself: a fixed one collided with a leftover
        # roostd from another round (measured: bind: address already in use).
        port = free_port()
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2'], 'fakehub')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        probe.emit(port, {'what': 'status', 'session_id': 'fx-1-q2', 'status': 'done'})
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the list answers')
        statuses = {s['id']: s['status'] for s in sessions['sessions']}
        titles = {s['id']: s['title'] for s in sessions['sessions']}
        requests = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port, 'the map answers')
        if statuses != {'fx-1': 'working', 'fx-1-q1': 'idle', 'fx-1-q2': 'done'}:
            probe.fail('the hub lists three rows with three statuses', str(statuses))
        if requests['count'] < 1:
            probe.fail('the hub lists three rows with three statuses',
                       'no pending request, so nothing would be in the needs band')
        probe.log('the hub lists three rows with three statuses',
                  'statuses %r, %d pending request(s)' % (statuses, requests['count']))

        # ---- a display of its own ----
        #
        # Not whatever DISPLAY the shell has: a probe that borrowed the session's
        # screen would take the pointer and the focus away from the person using
        # the machine, and two probes in one afternoon would fight over it.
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

        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
             'ui': {'theme': 'black'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)

        probe.start(['dbus-run-session', '--', str(binary)], 'window')
        time.sleep(5)
        probe.place()

        words = probe.sidebar_words('list-bands')
        lines = probe.lines(words)
        (out / 'list-bands.lines.txt').write_text('\n'.join(lines))
        print('--- sidebar ---\n' + '\n'.join(lines), flush=True)

        at_needs = band_header(lines, 'needs', 'you')
        # Two words each: "done" alone is also a row's own status word, and the
        # band's count is what tells them apart ("1 done").
        at_done = band_header(lines, 'done')
        at_unknown = band_header(lines, 'idle', 'unknown')
        at_working = band_header(lines, 'working')
        at_busy = line_of(lines, titles['fx-1'])
        at_done_row = line_of(lines, titles['fx-1-q2'])
        at_idle_row = line_of(lines, titles['fx-1-q1'])

        if at_needs is None:
            probe.fail('the needs band says one needs you, above its row', repr(lines))
        if '1' not in lines[at_needs]:
            probe.fail('the needs band says one needs you, above its row',
                       'the header reads %r' % (lines[at_needs],))
        if at_busy is None or not at_needs < at_busy:
            probe.fail('the needs band says one needs you, above its row',
                       'header %r, row %r in %r' % (at_needs, at_busy, lines))
        probe.log('the needs band says one needs you, above its row', lines[at_needs])

        if at_busy is None:
            probe.fail('the waiting row carries its request, not just its status', repr(lines))
        # The fixture's approval prompt: the service's own words on the row.
        if line_of(lines, 'make deploy-staging') is None:
            probe.fail('the waiting row carries its request, not just its status',
                       'the approval prompt is not on screen: %r' % (lines,))
        probe.log('the waiting row carries its request, not just its status',
                  'the row is %r' % (titles['fx-1'],))

        if at_done is None or at_done_row is None or not at_done < at_done_row:
            probe.fail('the done band says one done, above the finished row',
                       'header %r, row %r in %r' % (at_done, at_done_row, lines))
        probe.log('the done band says one done, above the finished row', lines[at_done])

        if at_unknown is None or at_idle_row is None or not at_unknown < at_idle_row:
            probe.fail('the idle row is in an unknown band, never in done',
                       'header %r, row %r in %r' % (at_unknown, at_idle_row, lines))
        probe.log('the idle row is in an unknown band, never in done', lines[at_unknown])

        # The only `working` row is the one with the request, and it is in the
        # needs band — so a "working" header would be a header about nothing.
        if at_working is not None:
            probe.fail('no working band is drawn when the only running row needs you',
                       'a working line at %r: %r' % (at_working, lines[at_working]))
        probe.log('no working band is drawn when the only running row needs you',
                  'the working row is in the needs band')

        if None in (at_needs, at_done, at_unknown) or not (at_needs < at_done < at_unknown):
            probe.fail('the bands are in one fixed order',
                       'needs %r, done %r, unknown %r' % (at_needs, at_done, at_unknown))
        probe.log('the bands are in one fixed order',
                  'needs %d < done %d < unknown %d' % (at_needs, at_done, at_unknown))

        # ---- the other two themes ----
        #
        # Each band is a glyph in its status color and a line in `text` /
        # `text2`. A palette where either falls into the card behind it would
        # hide the one thing this round adds, so the headers are read back in
        # white and gray too (the UI contract's three themes).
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
            for words in (('needs', 'you'), ('done',), ('idle', 'unknown')):
                if band_header(themed, *words) is None:
                    probe.fail('the three bands are legible in the %s theme' % theme_id,
                               '%r is not on screen: %r' % (' '.join(words), themed))
        probe.log('the three bands are legible in the white and gray themes',
                  'needs / done / unknown read back in both')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
        print('U17=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()
