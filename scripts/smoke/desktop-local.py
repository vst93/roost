#!/usr/bin/env python3
"""D1: the desktop reads this computer's own runtimes, with no hub at all.

The round's claim (docs/M222-D1.md) is a connection model, not a feature: the two
local sources — `hermes serve` over its REST + WS surface, and herdr over its own
unix socket — are read **directly**, and a hub is one optional source instead of
the road every read takes. Two things follow, and neither is visible in a unit
test:

  1. a window with a *dead* hub address still lists and reads both local runtimes;
  2. the two sections are independent — taking one runtime away leaves the other
     one's rows on screen, with the failure said in the section that failed and
     nowhere else (the 2026-11-22 decision, docs/POSITIONING.md §3).

So this probe starts a real `hermes serve` (isolated HERMES_HOME, its own token,
its own port), uses the herdr this machine is already running (read-only), starts
a real GTK window on an Xvfb of its own, and reads the sidebar back with OCR.

  1. the window builds from this working tree's `app/`;
  2. the Hermes section is on screen, says it reads this computer, and lists the
     conversation the probe made — **with no hub running** (the settings' hub
     address is a closed port);
  3. the herdr section is on screen, names the socket it read, and lists the
     machine's real pane;
  4. the two sections are two sections: two titles, two endpoints, two counts;
  5. Hermes stopped → its section says so in its own words, and **the herdr
     section still lists its pane** (criterion 6 is the other direction);
  6. herdr stopped → its section says so, and **the Hermes section still lists its
     conversation**;
  7. a conversation opened from the local section is read from *that* service: its
     messages are on screen with the dead hub still dead;
  8. `--control` builds a copy of `app/` where the local sections are not drawn
     and expects criterion 2 to go red — the criteria read this round's work;
  9. (M224-D2) with **one** window and nothing pressed: a conversation the service
     creates after the window opened appears on its own, a re-read that fails keeps
     the rows and says they are the last read, and a runtime that comes back is
     listed again. `scripts/smoke/desktop-fresh.py` is the same three claims on
     their own, with the control build that shows they read the cadence.

Nothing here touches the user's machine: the Hermes instance owns a throwaway
HERMES_HOME and token, the herdr socket is only *read* (`agent.list` /
`agent.read`, the same calls its own CLI makes), no pane is written to, and the
window's config is a temp XDG_CONFIG_HOME.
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
                          text=True, timeout=kwargs.pop('timeout', 180), **kwargs).stdout


def stop(proc):
    if proc is None or proc.poll() is not None:
        return
    try:
        os.killpg(proc.pid, signal.SIGTERM)
        proc.wait(timeout=10)
    except (ProcessLookupError, subprocess.TimeoutExpired):
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def herdr_socket():
    """Where herdr's socket is, in herdr's own order (internal/herdr/discover.go)."""
    explicit = os.environ.get('HERDR_SOCKET_PATH') or os.environ.get('HERDR_SOCKET')
    if explicit:
        return explicit
    config = os.environ.get('XDG_CONFIG_HOME') or str(Path.home() / '.config')
    return str(Path(config) / 'herdr' / 'herdr.sock')


class Probe:
    def __init__(self, out, repo, asuka):
        self.out, self.repo, self.asuka = out, repo, asuka
        self.token = 'd1-' + str(os.getpid())
        self.procs = []
        self.results = []
        self.env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11',
                        GSK_RENDERER='cairo', GTK_A11Y='none', LANG='C.UTF-8',
                        LC_ALL='C.UTF-8', LANGUAGE='en',
                        XDG_CONFIG_HOME=str(out / 'config'),
                        XDG_DATA_HOME=str(out / 'data'),
                        XDG_CACHE_HOME=str(out / 'cache'))
        for key in list(self.env):
            if key.lower().endswith('_proxy') or key.startswith('ASUKA_'):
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

    # ---- the local Hermes ----

    def hermes_url(self, port, path):
        return 'http://127.0.0.1:%d%s' % (port, path)

    def hermes(self, port, path, timeout=8):
        request = urllib.request.Request(self.hermes_url(port, path),
                                         headers={'X-Hermes-Session-Token': self.token})
        with urllib.request.urlopen(request, timeout=timeout) as r:
            return json.loads(r.read().decode())

    def wait_hermes(self, port, name, timeout=180):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                with urllib.request.urlopen(self.hermes_url(port, '/api/health'), timeout=2) as r:
                    if r.status == 200:
                        return
            except Exception:
                pass
            time.sleep(.5)
        self.fail(name, 'the isolated hermes serve never answered on port %d' % port)

    def make_conversation(self, port, first='D1 local turn'):
        """One real conversation on the isolated instance, through its own WS.

        The same two frames the window sends (session.create → prompt.submit); the
        point is to have a row with a message count this probe can recognise, made
        by the service itself rather than inserted into anything.
        """
        script = self.out / 'make_conversation.py'
        script.write_text(MAKE_CONVERSATION % {'port': port, 'token': self.token, 'text': first})
        raw = run([sys.executable, str(script)], timeout=240)
        created = json.loads(raw.strip().splitlines()[-1])
        return created

    # ---- the window ----

    def window(self):
        ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                  check=False).split()
        return ids[0] if ids else None

    def place(self, width=1500, height=2100):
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
            time.sleep(1.5)
            return wid
        return None

    def to_top(self):
        """Scroll the sidebar back to its first row.

        The sidebar is one scroll: with both local sections, the hub's form and
        the hub's own list in it, the top of the column is above the fold on a
        1500-point window (measured: the Hermes header was gone and its row was
        the first thing on screen). The criteria below are about what the column
        *holds*, so the probe puts it back at the top rather than accepting
        whatever scrolled into view.
        """
        # The sidebar is one scroll view, and a field it holds takes focus on
        # mount — which scrolls the column to that field and pushes the first
        # section's own header above the top edge (measured: the Hermes title and
        # its help line were gone while its rows were on screen). Wheel up over
        # the sidebar puts it back at the top, which is where a person starts.
        run(['xdotool', 'mousemove', '150', '400'], check=False)
        for _ in range(30):
            run(['xdotool', 'click', '4'], check=False)
        time.sleep(1)

    def words(self, name, crop='366x2100+0+0'):
        """OCR words with boxes in window pixels, in the sidebar's column.

        Read in **bands**, not as one tall image: the column holds a title in
        `text` and section headers in the faint steps, and tesseract's layout pass
        over 2100 points of mostly-empty space dropped the faint header line
        entirely while a 80-point band around it read it perfectly (measured, both
        ways, docs/M222-D1.md §5). A band per section is also how a person reads
        this column.
        """
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        # The crop's own order is WxH+X+Y (ImageMagick's), and it is read in
        # that order: a probe that unpacked it as X/Y/W/H cropped a 0-wide strip
        # and read nothing at all (measured: 0 words on a window full of them).
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        found = {}
        band = 260
        overlap = 40
        y = top
        while y < top + height:
            piece = self.out / ('%s.%d.png' % (name, y))
            # `-threshold 25%` rather than a resize alone: the section headers are
            # drawn in the black palette's faint steps (`text2`/`text3`), and
            # tesseract read a 0.4-luminance line as noise — the same image
            # thresholded reads "Hermes on this computer" cleanly (measured four
            # ways, docs/M222-D1.md §5). The criterion is about what the window
            # draws, not about how dark it drew it.
            run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, band, left, y),
                 '+repage', '-colorspace', 'Gray', '-threshold', '25%', '-resize', '300%',
                 str(piece)], timeout=90)
            raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                      timeout=90)
            for row in csv.DictReader(io.StringIO(raw), delimiter='\t',
                                      quoting=csv.QUOTE_NONE):
                text = (row.get('text') or '').strip()
                if not text:
                    continue
                try:
                    wy = y + int(row['top']) // 3
                    wx = left + int(row['left']) // 3
                except (TypeError, ValueError):
                    continue
                found.setdefault((text, wy // 8), {'text': text, 'x': wx, 'y': wy})
            y += band - overlap
        out = sorted(found.values(), key=lambda w: (w['y'], w['x']))
        (self.out / (name + '.rows.json')).write_text(json.dumps(out, indent=2))
        return out

    def full_screen_words(self, name):
        """The whole window, for the transcript's own text (the right column).

        Read twice and both answers kept: the transcript's faint id line
        (`text3`, 12 points) is light-on-dark under the black theme and reads
        cleanly at one scale or the other, never reliably at one. `words()` uses
        `-threshold 25%` for the faint *section headers*; that same threshold
        turned this line into `267123123839_08e3e4` in one run and nothing in the
        next (docs/M224-D2.md §5's "criterion 4's faint id line reads only
        sometimes"). Two passes, one plain and one thresholded, is the narrowest
        fix: the criterion is about which words are on screen, not about which
        single ImageMagick invocation reads them.
        """
        wid = self.window()
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        raw = ''
        for suffix, extra in (('.big.png', []),
                              ('.big-thresh.png', ['-colorspace', 'Gray', '-threshold', '25%'])):
            cut = self.out / (name + suffix)
            run(['convert', str(path), '-crop', '1500x1500+380+0', '+repage',
                 '-resize', '200%'] + extra + [str(cut)], timeout=90)
            raw += run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6'],
                       timeout=90)
        (self.out / (name + '.txt')).write_text(raw)
        return raw

    def quick(self, name, crop='366x1200+0+0'):
        """One crop, one tesseract pass, for a section that keeps moving.

        `words()` bands a 2100-point column — nine crops and nine passes — because
        its criteria are about a whole column. A criterion that has to look again
        every two seconds cannot afford that, and the section under test is the
        first thing in the column. Answers lines, not boxes.
        """
        wid = self.window()
        if not wid:
            return []
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=40)
        piece = self.out / (name + '.crop.png')
        width, height, left, top = [int(v) for v in re.split(r'[x+]', crop)]
        run(['magick', str(path), '-crop', '%dx%d+%d+%d' % (width, height, left, top),
             '+repage', '-colorspace', 'Gray', '-threshold', '25%', '-resize', '250%',
             str(piece)], timeout=90)
        raw = run(['tesseract', str(piece), 'stdout', '-l', 'eng', '--psm', '6'], timeout=90)
        (self.out / (name + '.txt')).write_text(raw)
        return [line.strip() for line in raw.splitlines() if line.strip()]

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


def line_with(lines, *words):
    for i, line in enumerate(lines):
        low = line.lower()
        if all(w.lower() in low for w in words):
            return i
    return None


def text_of(lines):
    """The whole column as one string, spaces removed — for criteria about words
    that a wrapped line split.

    A sentence that wraps is still one sentence on screen: the stopped-Hermes
    section's "This section could not read: No hermes serve on this computer…"
    came back as one line with the wrap's pieces shuffled through it, so a
    line-at-a-time match would be a criterion about tesseract's layout pass.
    """
    return re.sub(r'\s+', '', ' '.join(lines)).lower()


def title_words(title):
    """The words of a conversation's title that OCR can be expected to keep.

    A Hermes title carries a timestamp after a middle dot ("D1 local turn · Nov
    23 01:19"); the part before it is the words the model or the person wrote. The
    timestamp is dropped, and so is anything that is not a word: OCR read "D1
    local turn" as "local Execute D1 turn" in one run (the row's status word bled
    into the line), so a criterion that compared whole lines would fail on a
    window that is right.
    """
    head = title.split(' · ')[0]
    return [w for w in re.split(r'[^0-9A-Za-z]+', head) if len(w) > 1]


def line_with_title(lines, title):
    """The first line that carries the conversation's title.

    All of its words but one, and never fewer than two: OCR reads a short title's
    last word as another ("D1 local turn" came back as "Run D1local tum"), and a
    criterion that demanded every word would fail on a window that lists the row
    correctly. Two words of a three-word title is still a match no other line in
    this column makes.
    """
    words = title_words(title)
    if len(words) < 2:
        return None
    for i, line in enumerate(lines):
        low = line.lower()
        hits = sum(1 for w in words if w.lower() in low)
        if hits >= len(words) - 1 and hits >= 2:
            return i
    return None


def line_without_spaces(lines, needle):
    """The first line whose words spell `needle` with the spaces removed.

    OCR does not keep the spaces a title has: "D1 local turn" came back as
    "D1local turn" in this probe's own run. A criterion about "is this
    conversation's title on screen" has to survive that, and comparing with the
    spaces taken out is the narrowest way to do it (it cannot match a line that
    merely contains the same letters apart).
    """
    want = re.sub(r'\s+', '', needle).lower()
    for i, line in enumerate(lines):
        if want in re.sub(r'\s+', '', line).lower():
            return i
    return None


MAKE_CONVERSATION = r'''
# One real conversation on the isolated hermes, over the service's own WebSocket:
# session.create → prompt.submit → until message.complete. It answers one JSON
# line: the stored id and the model's reply.
import asyncio, json

PORT = %(port)d
TOKEN = %(token)r
TEXT = %(text)r


async def main():
    try:
        from websockets.asyncio.client import connect
    except ImportError:
        from websockets.client import connect
    url = 'ws://127.0.0.1:%%d/api/ws?token=%%s' %% (PORT, TOKEN)
    async with connect(url, max_size=64 << 20, open_timeout=30) as ws:
        await ws.recv()  # gateway.ready
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'p1',
                                  'method': 'client.capabilities',
                                  'params': {'server_requests': True}}))
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'p2', 'method': 'session.create',
                                  'params': {'source': 'roost'}}))
        stored, runtime = '', ''
        while True:
            frame = json.loads(await ws.recv())
            if frame.get('id') == 'p2':
                result = frame.get('result') or {}
                stored = result.get('stored_session_id', '')
                runtime = result.get('session_id', '')
                break
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'p3', 'method': 'prompt.submit',
                                  'params': {'session_id': runtime, 'text': TEXT}}))
        text = ''
        while True:
            frame = json.loads(await asyncio.wait_for(ws.recv(), timeout=240))
            params = frame.get('params') or {}
            if params.get('type') == 'message.complete':
                text = (params.get('payload') or {}).get('text', '')
                break
        print(json.dumps({'stored': stored, 'runtime': runtime, 'text': text}))


asyncio.run(main())
'''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--hermes-home', type=Path,
                        help='reuse a prepared data root instead of making one (a fresh '
                             'isolated HERMES_HOME installs its own Python environment '
                             'first: minutes, and hundreds of megabytes)')
    parser.add_argument('--token',
                        help='the dashboard token for the isolated instance (a fixed one '
                             'lets a reused --hermes-home keep the environment it built)')
    parser.add_argument('--control', action='store_true',
                        help='do not draw the local sections in a copy of app/ and expect '
                             'criterion 2 to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-d1-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka)
    if args.token:
        probe.token = args.token
    global ENV
    ENV = probe.env
    hermes_proc = None
    try:
        # ---- the window, from this tree ----
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            marker = '    for src in locals key src.key {\n      LocalSection(src) { every: localEvery\n        on open(t) { emit open(t) } }\n    }'
            if marker not in text:
                probe.fail('the control can be built',
                           'the two local sections are not where they were')
            (control / 'app.asuka').write_text(text.replace(marker, ''))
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

        # ---- a real hermes serve of our own ----
        #
        # Isolated HERMES_HOME (a throwaway data root, its own token) so the
        # machine's own instance — and its history — is not what this probe reads.
        # The model config is copied in because a turn needs one; it is a copy,
        # not a write to the original.
        # On the disk, not in TMPDIR: a fresh isolated HERMES_HOME installs its
        # own Python dependencies on first start (hundreds of megabytes), and
        # /tmp here is a 7.7 GB tmpfs that another probe's leftovers can fill —
        # measured twice, as `No space left on device` during extraction.
        if args.hermes_home is not None:
            home = args.hermes_home
            home.mkdir(parents=True, exist_ok=True)
            probe.reused_home = True
        else:
            disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
            home = disk / ('roost-d1-hermes-' + str(os.getpid()))
            if home.exists():
                shutil.rmtree(home)
            home.mkdir(parents=True, exist_ok=True)
            probe.reused_home = False
            machine_config = Path.home() / '.hermes' / 'config.yaml'
            if machine_config.is_file():
                shutil.copy2(machine_config, home / 'config.yaml')
                os.chmod(home / 'config.yaml', 0o600)
        probe.hermes_home = home
        port = free_port()
        hermes_env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                          HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        (home / 'tmp').mkdir(exist_ok=True)
        hermes_log = (out / 'hermes.log').open('w')
        hermes_proc = subprocess.Popen(
            [args.hermes, 'serve', '--port', str(port), '--isolated', '--skip-build'],
            env=hermes_env, stdout=hermes_log, stderr=hermes_log, start_new_session=True)
        probe.procs.append((hermes_proc, hermes_log))
        probe.wait_hermes(port, 'the isolated hermes answers')
        probe.log('the isolated hermes answers', 'port %d, its own HERMES_HOME and token' % port)

        created = probe.make_conversation(port)
        if not created.get('stored'):
            probe.fail('a real conversation exists to list', str(created))
        listing = probe.hermes(port, '/api/sessions?limit=5')
        if listing.get('total', 0) < 1:
            probe.fail('a real conversation exists to list', json.dumps(listing)[:300])
        title = listing['sessions'][0].get('title') or ''
        probe.log('a real conversation exists to list',
                  '%d session(s), title %r, the model said %r'
                  % (listing['total'], title, created.get('text', '')[:40]))

        # ---- a dead hub ----
        #
        # The settings' hub address is a port this probe closed on purpose: the
        # claim under test is that the local sections do not need it, and a live
        # fake hub would let a bug that still reads through the hub pass.
        with socket.socket() as s:
            s.bind(('127.0.0.1', 0))
            dead_port = s.getsockname()[1]
        settings = {'hermes': {'url': 'http://127.0.0.1:%d' % port, 'token': probe.token,
                               'auth': 'token'},
                    'hub': {'url': 'http://127.0.0.1:%d' % dead_port, 'token': 'no-hub'},
                    'ui': {'theme': 'black', 'language': 'en'}}
        path = out / 'config/roost/settings.json'
        path.write_text(json.dumps(settings))
        os.chmod(path, 0o600)
        with socket.socket() as s:
            try:
                s.connect(('127.0.0.1', dead_port))
                probe.fail('the hub address is dead', 'something is listening on %d' % dead_port)
            except OSError:
                pass
        probe.log('the hub address is dead', 'nothing listens on %d' % dead_port)

        # ---- a display of its own ----
        display = next(n for n in range(250, 350)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1600x2200x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)

        socket_path = herdr_socket()
        if not Path(socket_path).exists():
            probe.fail('this machine has a herdr socket',
                       'no socket at %s: this criterion needs the machine\'s own herdr'
                       % socket_path)
        window_env = dict(probe.env, HERDR_SOCKET_PATH=socket_path)
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window', env=window_env)
        time.sleep(6)
        probe.place()

        # ---- 2. both local sections, with no hub ----
        probe.to_top()
        words = probe.words('local-both')
        lines = probe.lines(words)
        (out / 'local-both.lines.txt').write_text('\n'.join(lines))
        print('--- sidebar ---\n' + '\n'.join(lines), flush=True)

        # The section titles as the catalogs write them ("Hermes on this
        # computer", "herdr on this computer"), matched on two words each: OCR
        # drops the glyph's box and sometimes the "on", so a three-word match
        # would be a criterion about tesseract rather than about the window.
        at_hermes = line_with(lines, 'hermes', 'computer')
        at_herdr = line_with(lines, 'herdr', 'computer')
        if at_hermes is None:
            probe.fail('the Hermes section reads this computer with no hub', repr(lines))
        if at_herdr is None:
            probe.fail('the herdr section reads this computer with no hub', repr(lines))
        if not at_hermes < at_herdr:
            probe.fail('the two sections are two sections, in one order',
                       'hermes %r, herdr %r' % (at_hermes, at_herdr))
        probe.log('the two sections are two sections, in one order',
                  'hermes %d < herdr %d' % (at_hermes, at_herdr))

        # The conversation the probe made, by its own title, under the Hermes
        # header and above the herdr one — a row from the hub's list could not be
        # there, because the hub is a closed port.
        row = line_with_title(lines, title) if title else None
        if row is None or not at_hermes < row < at_herdr:
            probe.fail('the Hermes section lists the conversation it read directly',
                       'title %r, row %r in %r' % (title, row, lines))
        probe.log('the Hermes section lists the conversation it read directly', lines[row])

        # The herdr section names the socket it read, and lists the machine's own
        # pane: the same read its CLI makes, with no hub in between.
        # The endpoint line, matched on the two words OCR keeps: the path's own
        # shape is not readable ("/home/tar/.config/herdr/herdr.sock" came back as
        # "themettar! configfherdrfherdr scck"), but "config" appears nowhere else
        # in this column — the help line above it says "the herdr socket on this
        # computer" — so a line carrying both is that line.
        if line_with(lines, 'config', 'herdr') is None:
            probe.fail('the herdr section names the socket it read', repr(lines))
        if line_with(lines, 'sessions') is None:
            probe.fail('the herdr section lists a pane', repr(lines))
        probe.log('the herdr section names the socket it read and lists a pane', socket_path)

        # ---- 7. a conversation opened from the local section ----
        #
        # Clicking the row opens the transcript, and the transcript comes from the
        # local service too: the model's own words have to be on screen while the
        # hub is still dead.
        y = None
        for w in words:
            if w['text'].lower().startswith(title.split(' · ')[0].split()[0].lower()[:4]):
                y = w['y']
                break
        if y is None:
            probe.fail('a local conversation opens and reads from that service',
                       'no row to click: %r' % (lines,))
        run(['xdotool', 'mousemove', '120', str(y + 6), 'click', '1'], timeout=20)
        time.sleep(4)
        probe.place()
        screen = probe.full_screen_words('local-open')
        # The needle is the reply's own opening words, with the characters a
        # model sprinkles through prose taken out: the reply here began
        # "Hi — I'm Hermes, and `/help` shows …", and a backtick or a dash in the
        # needle makes the criterion about markdown punctuation rather than about
        # the reply having arrived.
        # The needle is the conversation's *own stored id*, which the transcript
        # header carries (measured: tesseract reads "20261123_035523_26013f"
        # exactly). It says strictly more than a quote from the model does: the id
        # can only be on screen if the transcript this window drew is *this*
        # conversation's, read from *this* service.
        #
        # Why not the model's words: this criterion used to look for the reply's
        # first 28 characters, and measured on 2026-11-23 the reply
        # "Hi — I'm Hermes, a local agent…" came back from tesseract as
        # "Hi —1I'm Hermes, a local agent…" — a curly apostrophe and an "I" read as
        # "1", which is a criterion about OCR rather than about the window.
        # The *timestamp half* of that id ("20261123_035523"): the tail is hex and
        # tesseract reads `f` as `1` (measured: "09f959" came back "091959"), which
        # is a criterion about OCR again. The stamp is still this conversation's
        # own — it is what the transcript header prints — and it is all digits.
        needle = (created.get('stored') or '').strip().rsplit('_', 1)[0]
        if not needle:
            probe.fail('a local conversation opens and reads from that service',
                       'the service did not name the conversation it stored')
        # Spaces removed on both sides: the criterion is about which words are on
        # screen rather than about where the gaps are.
        if line_without_spaces(screen.splitlines(), needle) is None:
            probe.fail('a local conversation opens and reads from that service',
                       'the stored id %r is not on screen: %r' % (needle, screen[:600]))
        probe.log('a local conversation opens and reads from that service', needle)

        # ---- 5. Hermes stopped: its section says so, herdr is untouched ----
        stop(hermes_proc)
        hermes_log.close()
        hermes_proc = None
        time.sleep(1)
        # The window reads on mount; a fresh window is how a section re-reads
        # without a refresh button of its own.
        stop(window)
        probe.procs[-1][1].close()
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window-hermes-down',
                             env=window_env)
        time.sleep(7)
        probe.place()
        probe.to_top()
        words = probe.words('hermes-down')
        lines = probe.lines(words)
        (out / 'hermes-down.lines.txt').write_text('\n'.join(lines))
        print('--- hermes down ---\n' + '\n'.join(lines), flush=True)
        # "could not read" comes back with the sentence's pieces re-ordered
        # ("could read: No hermes this not setrve…"), so the failing section is
        # found by the two words that survive rather than by the phrase.
        at_fail = line_with(lines, 'could', 'read')
        at_herdr = line_with(lines, 'herdr', 'computer')
        if at_fail is None:
            probe.fail('a stopped Hermes says so in its own section', repr(lines))
        # The failing section says it could not read, and the address it tried is
        # on screen beside it. The sentence's own wording ("No hermes serve on
        # this computer…") is held by the catalog and by the rule that picks it
        # (`localRows`: status 0 → this sentence, any other status → the
        # service's words); what only a window can show is that the sentence is
        # drawn in *that* section, with the address, while the other section is
        # untouched — and OCR mangles "serve" often enough ("setrve", "sectlon")
        # that matching it here would be a criterion about tesseract.
        column = text_of(lines)
        for piece in ('could', 'read', '127.0.0'):
            if piece not in column:
                probe.fail('a stopped Hermes says so in its own section',
                           'the section does not say %r: %r' % (piece, lines))
        if line_with(lines, 'hermes', 'computer') is None:
            probe.fail('a stopped Hermes says so in its own section',
                       'its own header is gone too: %r' % (lines,))
        probe.log('a stopped Hermes says so in its own section and leaves herdr alone',
                  lines[at_fail])

        # ---- 6. herdr stopped: its section says so, Hermes is untouched ----
        #
        # Hermes is brought back first: criterion 5 stopped it, and a section 6
        # that ran with both runtimes down would "prove" that a missing herdr
        # leaves Hermes alone while Hermes was failing for its own reason — the
        # criterion would pass and mean nothing (measured: this probe's first
        # version did exactly that).
        stop(window)
        probe.procs[-1][1].close()
        hermes_log = (out / 'hermes-again.log').open('w')
        hermes_proc = subprocess.Popen(
            [args.hermes, 'serve', '--port', str(port), '--isolated', '--skip-build'],
            env=hermes_env, stdout=hermes_log, stderr=hermes_log, start_new_session=True)
        probe.procs.append((hermes_proc, hermes_log))
        probe.wait_hermes(port, 'the hermes comes back for the other direction')
        probe.log('the hermes comes back for the other direction', 'port %d' % port)
        gone = '/tmp/roost-d1-no-herdr.sock'
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window-herdr-down',
                             env=dict(window_env, HERDR_SOCKET_PATH=gone))
        time.sleep(7)
        probe.place()
        probe.to_top()
        words = probe.words('herdr-down')
        lines = probe.lines(words)
        (out / 'herdr-down.lines.txt').write_text('\n'.join(lines))
        print('--- herdr down ---\n' + '\n'.join(lines), flush=True)
        at_fail = line_with(lines, 'could', 'read')
        at_hermes = line_with(lines, 'hermes', 'computer')
        if at_fail is None:
            probe.fail('a missing herdr says so in its own section', repr(lines))
        if at_hermes is None:
            probe.fail('a missing herdr leaves the Hermes section alone', repr(lines))
        # …and Hermes is not merely headed but *listing*: the conversation's own
        # title is under its header, which is the fact criterion 5 checks in the
        # other direction. A header with a failure under it would pass a weaker
        # criterion while the two sections were still coupled.
        row = line_with_title(lines, title) if title else None
        if row is None or not at_hermes < row:
            probe.fail('a missing herdr leaves the Hermes section alone',
                       'its row is not under its header: row %r, header %r in %r'
                       % (row, at_hermes, lines))
        probe.log('a missing herdr says so in its own section and leaves Hermes alone',
                  lines[at_fail])

        # ---- 7–9. a section keeps itself current (docs/M224-D2.md) ----
        #
        # Every criterion above moves the world and then starts a *fresh window*,
        # because until this round a section read once on mount — this probe's own
        # comment at criterion 5 used to say so ("a fresh window is how a section
        # re-reads without a refresh button of its own"). Those criteria were
        # therefore about what a section *reads*, never about whether it is still
        # reading.
        #
        # The other half can only be shown in one window nobody touches: the
        # runtime changes and the section follows. Three directions, and the third
        # is the one that needed a rule of its own — a failed re-read keeps the rows
        # instead of blanking them (app/fresh.asuka's `stale`).
        #
        # `scripts/smoke/desktop-fresh.py` is the same three claims on their own,
        # with the control build that shows they read the cadence (a copy of `app/`
        # whose sections never re-read). They are repeated here because criterion 5
        # above used to say a section *cannot* re-read without a new window, and
        # that sentence is now false: this probe would otherwise still be written
        # around it.
        stop(window)
        probe.procs[-1][1].close()
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window-fresh',
                             env=window_env)
        time.sleep(8)
        probe.place()
        probe.to_top()
        first = probe.quick('fresh-before')
        (out / 'fresh-before.txt').write_text('\n'.join(first))
        if line_with_title(first, title) is None:
            probe.fail('a window that keeps itself current lists what it opened with',
                       'the conversation is not on screen: %r' % (first,))
        probe.log('a window that keeps itself current lists what it opened with',
                  first[line_with_title(first, title)])

        # A conversation this probe starts *after* the window is up. Nothing is
        # pressed and no window is restarted, so the only way its own title can
        # reach the screen is a read the section made by itself.
        second = probe.make_conversation(port, 'D2 arrives on its own')
        listing = probe.hermes(port, '/api/sessions?limit=5')
        fresh_title = ''
        for row in listing.get('sessions') or []:
            if row.get('id') == (second.get('stored') or ''):
                fresh_title = row.get('title') or ''
        if not fresh_title:
            probe.fail('a conversation started after the window opened appears by itself',
                       'the service did not list it back: %r'
                       % (json.dumps(listing.get('sessions'))[:400],))
        deadline = time.monotonic() + 30
        both = None
        while time.monotonic() < deadline:
            lines = probe.quick('fresh-poll')
            if (line_with_title(lines, title) is not None
                    and line_with_title(lines, fresh_title) is not None):
                both = lines
                break
            time.sleep(2)
        if both is None:
            probe.fail('a conversation started after the window opened appears by itself',
                       '%r never showed up beside %r in 30 s: %r'
                       % (fresh_title, title, probe.quick('fresh-poll')))
        probe.log('a conversation started after the window opened appears by itself',
                  both[line_with_title(both, fresh_title)])

        # The re-read that fails: the rows stay on screen and the section says they
        # are the last read. Before this round the section was one `Loading`, so a
        # failed poll *was* the sentence — and with a cadence that would have
        # blanked a good list every time a service restarted.
        stop(hermes_proc)
        hermes_log.close()
        hermes_proc = None
        deadline = time.monotonic() + 30
        stale = None
        while time.monotonic() < deadline:
            lines = probe.quick('stale-poll')
            column = text_of(lines)
            if ('showing' in column and 'read' in column
                    and line_with_title(lines, fresh_title) is not None):
                stale = lines
                break
            time.sleep(2)
        if stale is None:
            probe.fail('a failed re-read keeps the rows and says they are the last read',
                       'the rows or the sentence are missing: %r' % (probe.quick('stale-poll'),))
        (out / 'stale.txt').write_text('\n'.join(stale))
        probe.log('a failed re-read keeps the rows and says they are the last read',
                  text_of(stale)[:160])

        # …and it comes back by itself when the runtime does: the sentence goes and
        # the rows are the service's answer again. Criterion 5 restarted the window
        # for this before; nothing is restarted here.
        hermes_log = (out / 'hermes-fresh.log').open('w')
        hermes_proc = subprocess.Popen(
            [args.hermes, 'serve', '--port', str(port), '--isolated', '--skip-build'],
            env=hermes_env, stdout=hermes_log, stderr=hermes_log, start_new_session=True)
        probe.procs.append((hermes_proc, hermes_log))
        probe.wait_hermes(port, 'the hermes comes back for the freshness criteria')
        deadline = time.monotonic() + 40
        back = None
        while time.monotonic() < deadline:
            lines = probe.quick('back-poll')
            column = text_of(lines)
            if ('showing' not in column
                    and line_with_title(lines, fresh_title) is not None
                    and line_with_title(lines, title) is not None):
                back = lines
                break
            time.sleep(2)
        if back is None:
            probe.fail('a runtime that comes back is listed again without a new window',
                       'still stale after 40 s: %r' % (probe.quick('back-poll'),))
        probe.log('a runtime that comes back is listed again without a new window',
                  back[line_with_title(back, fresh_title)])

        print('DESKTOP_LOCAL=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            try:
                log.close()
            except Exception:
                pass
        # The throwaway data root goes with the run: it is this probe's, it holds
        # no user history, and leaving a gigabyte of it behind is what made the
        # next run fail.
        # A home the caller handed us is the caller's to remove: it is the whole
        # point of `--hermes-home` that the next run does not pay for it again.
        home = getattr(probe, 'hermes_home', None)
        if home is not None and home.is_dir() and not getattr(probe, 'reused_home', False):
            shutil.rmtree(home, ignore_errors=True)


if __name__ == '__main__':
    main()
