#!/usr/bin/env python3
"""U13: finding a word *inside* one conversation — the find field, in a real window.

The round's claim (docs/M215-U13.md) is the other half of "open the chat"
(docs/POSITIONING.md §1). U10 (docs/M212-U10.md) put the hub's index behind a
search box: it answers *which* conversation the words are in. It does not answer
*where*, and for Hermes it cannot — the index's hits carry no message row id
(internal/agent/hermes/read.go: MessageID is 0). So the find is a read of what
the window already holds, and these are the four things only a window shows:

  1. the field is drawn above the feed it filters, on the conversation (not on
     the list, and not on a channel that has nothing to find in);
  2. a word keeps the rows that show it and drops the others — the count line
     says how many of how many, rather than leaving a silently shorter feed;
  3. a word nothing shows says so, instead of the empty-conversation sentence
     (those are different facts: D0 rule 8);
  4. Clear puts the conversation back, and the sidebar was never filtered —
     the find decides which rows of one conversation to draw, nothing else.

So the probe runs the *real* hub (`scripts/fakehub`: real routes, real bearer
check, real SSE, a scripted agent), a real GTK window on it, and reads both
columns back with OCR.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture is loopback-only.

Usage: python3 scripts/smoke/desktop-find.py [--output DIR] [--control]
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

repo = Path(__file__).resolve().parents[2]
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')

# ENV is the probe's own environment, set once the display exists: every xdotool
# and import call has to look at the same X server the window is on.
ENV = None

# The two columns, in window pixels, for a 1280x1000 window: the sidebar is the
# 368-point pane every desktop probe since M190 measures, the right pane is what
# is left of it.
SIDEBAR = '380x1000+0+0'
DESK = '900x1000+380+0'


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
        self.token = 'u13-' + str(os.getpid())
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

    def words(self, name, crop=DESK):
        """OCR words with boxes in window pixels, cropped to one column."""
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
                        # The desk crop starts 380 points into the window, so
                        # its boxes are shifted back into window coordinates.
                        'x': int(row['left']) // 3 + (380 if crop != SIDEBAR else 0),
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


def flat(text):
    """OCR noise off a line: the ellipsis is U+2026 and reads back as three dots."""
    return re.sub(r'\s+', ' ', text.replace('\u2026', '...')).strip().lower()


def has_line(lines, needle):
    for line in lines:
        if needle.lower() in flat(line):
            return line
    return None


def counted(lines):
    """The feed's count line, whichever of its two shapes is on screen.

    Two answers, and the probe reads both: "3 events · hermes" (nothing being
    found) and "1 of 3 events match" (a find). Returns (matched, total) or None.
    """
    for line in lines:
        text = flat(line)
        # "1 of 3 events match" — OCR reads the words in any order it likes
        # (measured: "1 of 3 match events"), so the criterion is the two numbers
        # around "of" plus the word "match" somewhere on the line.
        m = re.search(r'(\d+)\s+of\s+(\d+)', text)
        if m and 'match' in text:
            return int(m.group(1)), int(m.group(2))
        # "3 events · hermes" — the agent's name is in the middle and OCR reads
        # the middle dot as anything, so one optional word is allowed between
        # the number and the noun (the fixture's agent is literally "fake").
        m = re.search(r'(\d+)\s+(?:[a-z]{2,12}\s+)?events?\b', text)
        if m and 'match' not in text:
            return int(m.group(1)), int(m.group(1))
    return None


def locate_find_row(probe, tag):
    """The find field, from OCR — never from a hardcoded coordinate.

    The count line is the reliable landmark: it is the only line in the right
    pane that starts with a number and the word "events", and it sits directly
    under the field. So the field is the row above it, on the column's own left
    edge (both are children of the same column, which is why they share an x).

    Returns (x, y) for a press in the middle of the field's text area.
    """
    words = probe.words(tag)
    lines = probe.lines(words)
    (probe.out / (tag + '.lines.txt')).write_text('\n'.join(lines))
    anchor = None
    for line in words:
        if re.fullmatch(r'\d+', line['text']) and line['y'] > 200:
            if anchor is None or line['y'] > anchor['y']:
                anchor = line
    if anchor is None:
        probe.fail('the feed says how many events it holds', 'no count line in %r' % (lines,))
    # 13-point count text, 8-point column gap, and a 44-point field above it:
    # the middle of the field is ~30 points above the count's own baseline.
    return anchor['x'] + 120, anchor['y'] - 30, anchor, lines


def type_find(probe, text, tag):
    x, y, anchor, lines = locate_find_row(probe, tag)
    probe.click(x, y)
    time.sleep(.4)
    run(['xdotool', 'key', 'ctrl+a'], check=False)
    time.sleep(.2)
    run(['xdotool', 'type', '--delay', '30', text])
    time.sleep(1.6)
    return x, y, anchor


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=cli)
    parser.add_argument('--control', action='store_true',
                        help='strip the find rule out of a copy of app/ and expect the '
                             'filter criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u13-'))
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with `shown` ignoring the find. If the
            # probe still passes, the criteria are reading something other than
            # this round's work.
            import shutil
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'transcript.asuka').read_text()
            if 'let shown = findRows(rows, q)' not in text:
                probe.fail('the control can be built', 'the find rule is not where it was')
            text = text.replace('let shown = findRows(rows, q)', 'let shown = rows')
            (control / 'transcript.asuka').write_text(text)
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

        # ---- one hub, three sessions in the list, one conversation of three events ----
        #
        # `--no-pending`: this round is about the feed, and the approval panel
        # above it (the default fixture's three requests) is tall enough to push
        # the count line and the find field below the fold. The panel is the
        # other rounds' subject; a probe that had to scroll to reach its own
        # control would be measuring the panel's height.
        port = 8487
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2', '--no-pending'], 'fakehub')
        agents = probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the hub lists')
        # The transcript, read from the hub: the criteria compare the screen with
        # this answer, not with a copy of the fixture in this file.
        # The primary agent's session, from the list the hub itself answers.
        name = agents['primary'] or agents['agents'][0]['name']
        sid = next(s['id'] for s in sessions['sessions'] if s['agent'] == name)
        page = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions/%s/transcript'
                               % (port, sid), 'the hub answers a transcript')
        events = page['events']
        if len(events) != 3:
            probe.fail('the conversation has the three events the probe is about', str(len(events)))
        probe.log('the hub answers the conversation',
                  '%d events, %d session(s) in the list' % (len(events), sessions['count']))

        # ---- a display of its own ----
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

        # ---- 1. open the conversation from the list ----
        words = probe.words('01-list', SIDEBAR)
        lines = probe.lines(words)
        (out / '01-list.lines.txt').write_text('\n'.join(lines))
        row = has_line(lines, 'deploy the staging build')
        if not row:
            probe.fail('the list has the conversation to open', 'no title in %r' % (lines,))
        title_word = next(w for w in words if w['text'].lower().startswith('deploy'))
        probe.click(title_word['x'] + title_word['w'] // 2, title_word['y'] + title_word['h'] // 2)
        time.sleep(2.5)

        # ---- 2. the feed says how much of the conversation it is holding ----
        words = probe.words('02-open')
        lines = probe.lines(words)
        (out / '02-open.lines.txt').write_text('\n'.join(lines))
        if counted(lines) != (3, 3):
            probe.fail('the feed says how many events it holds',
                       'expected "3 events", read %r from %r' % (counted(lines), lines))
        # The needle is a row's own tool name, read from the hub's answer, and
        # it is one word for two reasons: OCR reads a whole sentence differently
        # every run (measured here: "waiting on you" came back as "Waiting for +/
        # you"), and the approval panel above the feed says "Waiting for you" —
        # a needle that also matches the chrome would make the "no match" case
        # below unfalsifiable. `terminal` is on the tool row's fold and nowhere
        # else in this window.
        needle = next(e['tool_name'] for e in events if e['type'] == 'tool_result')
        if not needle or needle.lower() in ('hermes', 'fake'):
            probe.fail('the conversation holds the word this probe finds', str(events))
        probe.log('the word this probe finds is a row\'s own tool name', needle)
        said = has_line(lines, needle)
        if not said:
            probe.fail('the conversation is read as a feed before any find',
                       'no "%s" line among %r' % (needle, lines))
        probe.log('the conversation is read as a feed before any find', said)

        # ---- 3. a word only one row shows keeps that row and drops the others ----
        x, y, _ = type_find(probe, needle, '03-typed')
        probe.log('the find field is drawn above the feed it filters',
                  'typed at %d,%d (located from the count line, never hardcoded)' % (x, y))
        words = probe.words('04-found')
        lines = probe.lines(words)
        (out / '04-found.lines.txt').write_text('\n'.join(lines))
        if counted(lines) != (1, 3):
            probe.fail('a find says how many rows it kept, of how many',
                       'expected "1 of 3 events match", read %r from %r' % (counted(lines), lines))
        if not has_line(lines, needle):
            probe.fail('the row that shows the word is still drawn',
                       'the matching row is gone: %r' % (lines,))
        probe.log('a find keeps the rows that show the word, and counts them',
                  '"1 of 3 events match" and the matching row on screen')

        # ---- 4. a word nothing shows says so, and does not read as an empty conversation ----
        type_find(probe, 'nothing in here says this', '05-nonsense')
        words = probe.words('06-nothing')
        lines = probe.lines(words)
        (out / '06-nothing.lines.txt').write_text('\n'.join(lines))
        if not has_line(lines, 'nothing in this conversation matches'):
            probe.fail('a word with no match says so',
                       'no "nothing ... matches" line among %r' % (lines,))
        if has_line(lines, needle):
            probe.fail('a word with no match drops the rows it does not show',
                       'the matching row is still drawn under a "nothing matches" line: %r'
                       % (lines,))
        # The empty-conversation sentence is a different fact (the session has no
        # messages at all) — printing it under a find would be this window
        # describing a session it did not read.
        if has_line(lines, 'has no messages yet'):
            probe.fail('a find that matched nothing is not an empty conversation',
                       'the feed says the session has no messages: %r' % (lines,))
        probe.log('a word with no match says so instead of an empty conversation',
                  '"Nothing in this conversation matches." and no empty-feed sentence')

        # ---- 5. Clear puts the conversation back, and the sidebar was never filtered ----
        words = probe.words('07-clear-target')
        clear = [w for w in words
                 if w['text'].strip('.,:;').lower() in ('clear', 'clear find')]
        if not clear:
            probe.fail('Clear is offered while a find is on',
                       'no "clear find" in %r' % (probe.lines(words),))
        probe.click(clear[0]['x'] + clear[0]['w'] // 2, clear[0]['y'] + clear[0]['h'] // 2)
        time.sleep(1.6)
        words = probe.words('08-cleared')
        lines = probe.lines(words)
        (out / '08-cleared.lines.txt').write_text('\n'.join(lines))
        if counted(lines) != (3, 3):
            probe.fail('Clear puts the whole conversation back',
                       'expected "3 events", read %r from %r' % (counted(lines), lines))
        if not has_line(lines, needle):
            probe.fail('Clear puts the whole conversation back',
                       'the assistant line did not come back: %r' % (lines,))
        side = probe.lines(probe.words('09-sidebar', SIDEBAR))
        (out / '09-sidebar.lines.txt').write_text('\n'.join(side))
        if not has_line(side, 'quiet session 1'):
            probe.fail('the find does not touch the list beside it',
                       'the sidebar lost its rows: %r' % (side,))
        probe.log('Clear puts the conversation back and the list was never filtered',
                  '"3 events" again, and the sidebar still lists its own rows')

        # ---- 6. the same field on a white window ----
        #
        # The palette is three (PLAN.md D2), and a field drawn in the text
        # colour of the black theme would be a black field on a white page —
        # present in the tree, absent on the screen. So the window is restarted
        # on the white palette and the same find is made again.
        for proc, log in reversed(probe.procs):
            if log.name.endswith('window.log'):
                stop(proc)
        (out / 'config/roost/settings.json').write_text(json.dumps(
            {'hub': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token},
             'ui': {'theme': 'white'}}))
        os.chmod(out / 'config/roost/settings.json', 0o600)
        probe.start(['dbus-run-session', '--', str(binary)], 'window-white')
        time.sleep(6)
        probe.place()
        words = probe.words('10-white-list', SIDEBAR)
        row = has_line(probe.lines(words), 'deploy the staging build')
        if not row:
            probe.fail('the white window lists the same conversation',
                       'no title in %r' % (probe.lines(words),))
        probe.click(*(lambda w: (w['x'] + w['w'] // 2, w['y'] + w['h'] // 2))(
            next(w for w in words if w['text'].lower().startswith('deploy'))))
        time.sleep(2.5)
        type_find(probe, needle, '11-white-typed')
        words = probe.words('12-white-found')
        lines = probe.lines(words)
        (out / '12-white-found.lines.txt').write_text('\n'.join(lines))
        if counted(lines) != (1, 3):
            probe.fail('the find is readable on the white theme',
                       'expected "1 of 3 events match", read %r from %r' % (counted(lines), lines))
        probe.log('the find is readable on the white theme',
                  '"1 of 3 events match" on the white palette')
    except SystemExit:
        raise
    except Exception as exc:  # noqa: BLE001 — a probe that dies must say why
        probe.fail('the probe ran', '%s: %s' % (type(exc).__name__, exc))
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()
        print('FIND_LEFTOVER_PROCESSES=%d' % len(probe.procs), flush=True)
        print('DONE', flush=True)


if __name__ == '__main__':
    main()
