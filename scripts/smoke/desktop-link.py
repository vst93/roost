#!/usr/bin/env python3
"""U16: the live channel, said out loud — a real window on a hub that goes away.

The round's claim (docs/M217-U16.md): the conversation pane used to print a line
only while text was arriving ("writing the reply…"). Every other state of the
push feed left the same still screen behind, so a person waiting for a reply
could not tell a slow model from a hub that was gone — which is the problem
app/live/live.asuka opens with, and only half of it had been answered.

Four facts, and this probe reads each of them off the screen:

  1. a healthy channel with nothing arriving says nothing (a permanent "live"
     badge over a still conversation is noise);
  2. a hub that goes away is counted out loud — "reconnecting (attempt N)" —
     because the retry is invisible otherwise;
  3. a hub that *refused* the feed is not a bigger attempt: the status it
     answered with is drawn (401 here), and the retry stops;
  4. the way back is a button on that line. A refusal ends the feed task, so
     before this round the only way back was to close and reopen the session,
     which nothing on screen said.

The hub is `scripts/fakehub` (real routes, real bearer check, real SSE, a
scripted agent) and the failure is real: the fixture process is killed, restarted
under a token the window does not have, and finally restarted under the right one
— so the window meets a connection reset, a 401 and a healthy stream in turn.

Usage: python3 scripts/smoke/desktop-link.py [--output DIR] [--control]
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
# is left of it. The live line is drawn under the conversation's title, in the
# right column.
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


def kill(proc):
    """The hub going away is not a shutdown: no FIN-timeout, no goodbye frame.

    A SIGKILL to the process group is what a crashed service leaves behind, and
    it is the case the retry (app/live.asuka's `lost`) exists for. SIGTERM would
    let the hub close its streams politely, which is the *other* path.
    """
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGKILL)
    except ProcessLookupError:
        return
    proc.wait(timeout=8)


class Probe:
    def __init__(self, out):
        self.out = out
        self.token = 'u16-' + str(os.getpid())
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

    def wait_for_line(self, tag, needle, timeout=25, window=1.0):
        """OCR the desk column until a line contains `needle` — or until time is up.

        Every state in this probe arrives on its own schedule (a 2.5 s batch, then
        a growing pause), so a fixed sleep would be a guess about the backoff.
        The deadline is generous and the failure prints what the screen did say.
        """
        deadline = time.monotonic() + timeout
        seen = None
        attempt = 0
        while time.monotonic() < deadline:
            attempt = attempt + 1
            words = self.words('%s-%02d' % (tag, attempt))
            lines = self.lines(words)
            seen = lines
            (self.out / ('%s-%02d.lines.txt' % (tag, attempt))).write_text('\n'.join(lines))
            found = has_line(lines, needle)
            if found:
                return found, lines, words
            time.sleep(window)
        self.fail('the screen says %r' % needle,
                  'nothing like it in %r' % (seen,))
        return '', [], []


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
                        help='make `link` answer quiet always in a copy of app/, and expect the '
                             'first channel criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u16-'))
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with `link` blind to the channel's own
            # two facts. If the probe still passes, its criteria are reading
            # something other than this round's work.
            import shutil
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'live/live.asuka').read_text()
            for rule in ('if reader.stopped > 0 { return .refused(status: reader.stopped) }',
                         'if reader.tries > 0 { return .retrying(attempts: reader.tries) }'):
                if rule not in text:
                    probe.fail('the control can be built', 'the rule %r is not where it was' % rule)
                text = text.replace(rule, rule.replace('if ', 'if false && ', 1))
            (control / 'live/live.asuka').write_text(text)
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

        # ---- one hub, one conversation ----
        #
        # `--no-pending`: the approval panel is the other rounds' subject, and it
        # is tall enough to push the live line below the fold. `--extra-sessions 2`
        # keeps the sidebar's shape (a list with more than one row), which the
        # last criterion reads.
        port = 8489
        hub_args = [str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                    '--extra-sessions', '2', '--no-pending']
        hub = probe.start(hub_args + ['--token', probe.token], 'fakehub')
        agents = probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the hub lists')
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

        # ---- 2. a healthy channel with nothing arriving says nothing ----
        words = probe.words('02-quiet')
        lines = probe.lines(words)
        (out / '02-quiet.lines.txt').write_text('\n'.join(lines))
        if not has_line(lines, 'events'):
            probe.fail('the conversation is on screen before the hub is touched',
                       'no count line in %r' % (lines,))
        said = [l for l in lines
                if has_line([l], 'reconnecting') or has_line([l], 'refused live updates')]
        if said:
            probe.fail('a healthy channel says nothing about itself',
                       'a channel line is already on screen: %r' % (said,))
        probe.log('a healthy channel says nothing about itself',
                  'no channel line, and the conversation is drawn')

        # ---- 3. the hub going away is counted out loud ----
        kill(hub)
        line, lines, _ = probe.wait_for_line('03-gone', 'reconnecting', timeout=30)
        # The attempt number is the half that says "this is still being tried":
        # one line without it could be read as "gave up".
        if not re.search(r'attempt\s*\d+', flat(line)):
            probe.fail('a hub that went away is counted out loud',
                       'the line has no attempt number: %r' % (line,))
        if has_line(lines, 'refused live updates'):
            probe.fail('a connection that failed is not a refusal',
                       'the line claims the hub refused something it never answered: %r' % (lines,))
        probe.log('a hub that went away is counted out loud', repr(line))

        # ---- 4. a refusal is the hub's own fact, and it ends the retry ----
        #
        # Same address, different token: the window's bearer is now wrong, which
        # is the shape of a rotated token. The hub answers 401 in words of its
        # own, and the feed task must stop rather than keep asking.
        hub = probe.start(hub_args + ['--token', 'u16-not-the-windows-token'], 'fakehub-wrong')
        line, lines, _ = probe.wait_for_line('04-refused', 'refused live updates', timeout=40)
        if '401' not in flat(line):
            probe.fail('the refusal carries the status the hub answered with',
                       'no 401 on the line: %r' % (line,))
        probe.log('the hub\'s refusal carries its own status', repr(line))

        # ---- 5. the hub coming back does not undo a refusal on its own ----
        #
        # The retry ended at the 401, so a healthy hub behind the same address
        # changes nothing until a person asks: that is what makes the button the
        # way back, and it is why this window has one.
        kill(hub)
        hub = probe.start(hub_args + ['--token', probe.token], 'fakehub-right')
        probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub is back')
        time.sleep(8)
        words = probe.words('05-still-refused')
        lines = probe.lines(words)
        (out / '05-still-refused.lines.txt').write_text('\n'.join(lines))
        if not has_line(lines, 'refused live updates'):
            probe.fail('a refusal is not retried on its own',
                       'the line left by itself: %r' % (lines,))
        probe.log('a refusal is not retried on its own',
                  'the hub is healthy again and the line still says it refused')

        # ---- 6. the button on that line is the way back ----
        words = probe.words('06-button')
        candidates = [w for w in words if w['text'].strip('.,;:').lower().startswith('reconnect')]
        if not candidates:
            probe.fail('the refusal offers a way back',
                       'no "Reconnect live updates" on screen: %r' % (probe.lines(words),))
        target = candidates[0]
        probe.click(target['x'] + target['w'] // 2, target['y'] + target['h'] // 2)
        deadline = time.monotonic() + 25
        gone = False
        while time.monotonic() < deadline:
            words = probe.words('07-reconnected')
            lines = probe.lines(words)
            (out / '07-reconnected.lines.txt').write_text('\n'.join(lines))
            if not has_line(lines, 'refused live updates'):
                gone = True
                break
            time.sleep(1.5)
        if not gone:
            probe.fail('the button brings the channel back',
                       'the refusal line is still there after a press: %r' % (lines,))
        probe.log('the button brings the channel back', 'the refusal line is gone')

        # ---- 7. and the channel is really subscribed again ----
        #
        # Not "the line went away": the fixture counts its own subscribers, and
        # a frame emitted now has to reach one of them. The count is the hub's
        # fact, not the window's.
        subscribers = 0
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline and subscribers < 1:
            answer = probe.emit(port, {'what': 'status', 'status': 'working'})
            subscribers = answer.get('subscribers', 0)
            if subscribers < 1:
                time.sleep(1.5)
        if subscribers < 1:
            probe.fail('the channel is subscribed again',
                       'the fixture had no subscriber for the frame it emitted')
        probe.log('the channel is subscribed again',
                  'the fixture delivered a pushed frame to %d subscriber(s)' % subscribers)
    except SystemExit:
        raise
    except Exception as exc:  # noqa: BLE001 — a probe that dies must say why
        probe.fail('the probe ran', '%s: %s' % (type(exc).__name__, exc))
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()
        print('LINK_LEFTOVER_PROCESSES=%d' % len(probe.procs), flush=True)
        print('DONE', flush=True)


if __name__ == '__main__':
    main()
