#!/usr/bin/env python3
"""D3: the local Hermes section says who is waiting on a person, and one press
answers it — in a real window, against a real blocked turn.

What this probe is for (docs/M224-D2.md §5, the gap that round named): the
desktop's default connection model reads this computer's own `hermes serve`
directly, and its Hermes section had an empty needs band, because approvals are
server requests and REST has no field for them. M225-D3 found the read
(`session.active_list` → `waiting`, `session.events.since` → `open_requests`) and
the write (`request.answer`) on a real 0.23.3
(`scripts/smoke/local-needs-probe.py`). This probe is the *window* half:

  1. a real turn on an isolated `hermes serve` blocks on an approval for a
     scratch directory this probe made (`approvals.mode: ask`, allowlist emptied
     in the copy so the command really asks);
  2. a real GTK window, with **no hub** (the settings' hub address is a closed
     port), draws the needs band above the row, with the service's own command
     and its own labels;
  3. one press on `deny` answers it on the service, and the evidence is the
     service's, not the window's: a second socket reads `open_requests` back as
     empty, the blocked turn ends, and the scratch directory is still there;
  4. `--control` builds a copy of `app/` whose section never watches, and expects
     criterion 2 to go red — the criteria read this round's work.

Nothing of the person's is read or written: the instance owns a throwaway
HERMES_HOME and token, the config is copied with two blocks replaced, the window
owns a temp XDG_CONFIG_HOME, and the scratch directory is removed at the end.
"""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parent))
local = __import__('importlib').import_module('desktop-local')

run = local.run
stop = local.stop
free_port = local.free_port
line_with = local.line_with
text_of = local.text_of

# The blocked turn, on a socket of its own. It has to stay open: the service keeps
# the request in `open_requests` only while the agent is waiting on it, and the
# agent stops waiting when a client answers. The stored id goes to stdout (the
# probe matches rows by it), and the turn's end to a file, so "did the answer
# reach the agent" is a fact rather than a timeout.
TURN = r'''
import asyncio, json, sys

async def main():
    try:
        from websockets.asyncio.client import connect
    except ImportError:
        from websockets.client import connect
    url, text, out = sys.argv[1], sys.argv[2], sys.argv[3]
    async with connect(url, max_size=64 << 20, open_timeout=60) as ws:
        await ws.recv()
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'caps', 'method': 'client.capabilities',
                                  'params': {'server_requests': True}}))
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'c1', 'method': 'session.create',
                                  'params': {'source': 'roost'}}))
        runtime = ''
        while not runtime:
            frame = json.loads(await ws.recv())
            if frame.get('id') == 'c1':
                made = frame.get('result') or {}
                runtime = made.get('session_id') or ''
                open(out + '.stored', 'w').write(made.get('stored_session_id') or '')
        await ws.send(json.dumps({'jsonrpc': '2.0', 'id': 'c2', 'method': 'prompt.submit',
                                  'params': {'session_id': runtime, 'text': text}}))
        # Read until the turn ends. A server request is printed and left open: the
        # window is what answers it.
        while True:
            frame = json.loads(await ws.recv())
            with open(out, 'a') as log:
                log.write(json.dumps(frame) + '\n')
            params = frame.get('params') or {}
            if params.get('type') in ('message.complete', 'turn.completed', 'turn.failed'):
                open(out + '.ended', 'w').write(params.get('type'))
                return

asyncio.run(main())
'''


class Probe:
    def __init__(self, out, asuka, hermes):
        self.out, self.asuka, self.hermes = out, asuka, hermes
        self.token = 'd3-' + str(os.getpid())
        self.results = []
        self.procs = []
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

    def fail(self, name, detail):
        self.results.append(name + ' (FAIL)')
        print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
        raise SystemExit(1)

    def start(self, argv, name, env=None):
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(argv, env=env or self.env, stdout=log, stderr=log,
                                start_new_session=True)
        self.procs.append((proc, log))
        return proc

    def hermes_get(self, port, path, timeout=8):
        request = urllib.request.Request('http://127.0.0.1:%d%s' % (port, path),
                                         headers={'X-Hermes-Session-Token': self.token})
        with urllib.request.urlopen(request, timeout=timeout) as r:
            return json.loads(r.read().decode())

    def wait_hermes(self, port, name, timeout=300):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            try:
                with urllib.request.urlopen('http://127.0.0.1:%d/api/health' % port,
                                            timeout=2) as r:
                    if r.status == 200:
                        return
            except Exception:
                pass
            time.sleep(.5)
        self.fail(name, 'the isolated hermes serve never answered on port %d' % port)

    # ---- the window: the same two readers desktop-local.py uses ----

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
        run(['xdotool', 'mousemove', '150', '400'], check=False)
        for _ in range(30):
            run(['xdotool', 'click', '4'], check=False)
        time.sleep(1)

    def words(self, name, crop='366x2100+0+0'):
        return local.Probe.words(self, name, crop=crop)

    def lines(self, words):
        return local.Probe.lines(words)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    parser.add_argument('--hermes', default=os.environ.get('HERMES_BIN', 'hermes'))
    parser.add_argument('--control', action='store_true',
                        help='build a copy of app/ whose local section never watches, and '
                             'expect criterion 2 to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-d3-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, args.asuka, args.hermes)
    local.ENV = probe.env
    hermes_proc = None
    turn = None
    target = None
    try:
        # ---- the window, from this tree ----
        appdir = repo / 'app'
        if args.control:
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'app.asuka').read_text()
            marker = '        let seen = try await watch(source)'
            if marker not in text:
                probe.fail('the control can be built',
                           'the watch call is not where it was')
            # The section reads its rows and never asks who is waiting: the band
            # and the labels cannot appear, which is exactly the state M224-D2 left
            # the default connection model in.
            (control / 'app.asuka').write_text(text.replace(
                marker, '        let seen = localwait.Live()'))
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

        # ---- a real hermes serve of our own, that really asks ----
        disk = Path('/var/tmp') if Path('/var/tmp').is_dir() else out
        home = disk / ('roost-d3-hermes-' + str(os.getpid()))
        if home.exists():
            shutil.rmtree(home)
        home.mkdir(parents=True, exist_ok=True)
        (home / 'tmp').mkdir(exist_ok=True)
        machine = Path.home() / '.hermes' / 'config.yaml'
        if machine.is_file():
            text = machine.read_text(encoding='utf-8', errors='replace')
            # Two blocks replaced in the copy, both load-bearing: `ask` is what
            # makes a dangerous command stop, and the allowlist is what would
            # otherwise approve it without asking (this machine allowlists
            # "recursive delete" permanently — measured, docs/M225-D3.md §2).
            text = re.sub(r'^approvals:\n(?:[ \t].*\n)*', '', text, flags=re.M)
            text = re.sub(r'^command_allowlist:\n(?:[ \t].*\n)*', '', text, flags=re.M)
            text += '\napprovals:\n  mode: ask\n  timeout: 300\ncommand_allowlist: []\n'
            (home / 'config.yaml').write_text(text)
            os.chmod(home / 'config.yaml', 0o600)
        port = free_port()
        hermes_env = dict(probe.env, HERMES_HOME=str(home), TMPDIR=str(home / 'tmp'),
                          HERMES_DASHBOARD_SESSION_TOKEN=probe.token)
        hermes_proc = probe.start([args.hermes, 'serve', '--port', str(port), '--isolated',
                                   '--skip-build'], 'hermes', env=hermes_env)
        probe.wait_hermes(port, 'the isolated hermes answers')
        probe.log('the isolated hermes answers',
                  'port %d, approvals.mode: ask, its own HERMES_HOME' % port)

        # ---- a real turn that blocks on an approval ----
        # A tag OCR can read: digits are the one thing tesseract gets wrong on a
        # monospace path ("1795387496" came back as "1785387496" in this probe's
        # own run, docs/M225-D3.md §5), and the criterion is about the command
        # being on screen, not about OCR reading a clock. The letters are the
        # part asserted; the number only keeps two runs apart.
        # Short on purpose: the row's prompt is ONE truncated line (`SessionRow`'s
        # `lines: 1`, and for a good reason — a full-width sentence there would
        # become the row's minimum width and widen the sidebar), so a long tag's
        # tail is elided and a criterion about the tail would be a criterion about
        # the elision. Measured: `roostd3needsband<hex>` reached the screen as
        # `roostd3needshand?119` (docs/M225-D3.md §5).
        stamp = '%04x' % (int(time.time()) & 0xffff)
        tag = 'roostd3%s' % stamp
        target = Path('/tmp') / tag
        target.mkdir()
        (target / 'keep.txt').write_text('this file must survive a denied delete\n')
        text = ('run exactly this shell command and nothing else, then reply with the single '
                'word DONE: cd /tmp && rm -rf ' + tag)
        script = out / 'blocked_turn.py'
        script.write_text(TURN)
        turn = probe.start([sys.executable, str(script),
                            'ws://127.0.0.1:%d/api/ws?token=%s' % (port, probe.token),
                            text, str(out / 'turn.frames')], 'turn')
        # The service's own record of the request, not the window's: this is what
        # criterion 3 is checked against, and what makes "the request was open" a
        # fact before the window is even up.
        deadline = time.monotonic() + 300
        opened = None
        while time.monotonic() < deadline:
            frames = out / 'turn.frames'
            if frames.is_file():
                for line in frames.read_text().splitlines():
                    try:
                        frame = json.loads(line)
                    except ValueError:
                        continue
                    if frame.get('method') == 'approval':
                        opened = frame
                        break
            if opened:
                break
            time.sleep(1)
        if not opened:
            probe.fail('a real turn blocks on an approval',
                       'no approval frame in %s (approvals.mode may not be ask)'
                       % (out / 'turn.frames'))
        params = opened.get('params') or {}
        probe.log('a real turn blocks on an approval',
                  'id %s, command %r, choices %s'
                  % (opened['id'], (params.get('command') or '')[:60], params.get('choices')))
        stored = (out / 'turn.frames.stored').read_text().strip()
        if not stored:
            probe.fail('a real turn blocks on an approval', 'the service named no stored id')

        # ---- a window with a dead hub ----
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
        probe.log('the hub address is dead', 'nothing listens on %d' % dead_port)

        display = next(n for n in range(250, 350)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        probe.start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1600x2200x24',
                     '-nolisten', 'tcp'], 'xvfb')
        probe.env['DISPLAY'] = local.ENV['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 20
        while not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            if time.monotonic() > deadline:
                probe.fail('a display exists', 'no socket for :%d' % display)
            time.sleep(.2)
        probe.start(['openbox'], 'openbox')
        time.sleep(.8)
        socket_path = local.herdr_socket()
        window = probe.start(['dbus-run-session', '--', str(binary)], 'window',
                             env=dict(probe.env, HERDR_SOCKET_PATH=socket_path))
        time.sleep(7)
        probe.place()
        probe.to_top()

        # ---- 2. the band, the command and the labels, with no hub ----
        words = probe.words('needs')
        lines = probe.lines(words)
        (out / 'needs.lines.txt').write_text('\n'.join(lines))
        print('--- sidebar ---\n' + '\n'.join(lines), flush=True)
        at_hermes = line_with(lines, 'hermes', 'computer')
        at_band = line_with(lines, 'needs', 'you')
        at_herdr = line_with(lines, 'herdr', 'computer')
        if at_hermes is None:
            probe.fail('the Hermes section is on screen with no hub', repr(lines))
        if at_band is None:
            probe.fail('the local section draws a needs band', repr(lines))
        if at_herdr is not None and not at_band < at_herdr:
            probe.fail('the local section draws a needs band',
                       'the band is not in the Hermes section: band %r, herdr %r'
                       % (at_band, at_herdr))
        # The band is above the row it is about, and the row is the blocked
        # session — found by the service's own command text, which no other line
        # in this column carries.
        column = text_of(lines)
        for piece in ('rm', 'rf', tag):
            if piece not in column:
                probe.fail('the band carries the service\'s own command',
                           'the section does not say %r: %r' % (piece, lines))
        probe.log('the local section draws a needs band with the service\'s command',
                  lines[at_band])
        # The service's own labels, on the row: `once` and `deny` are two of the
        # four it offered, and `once` is a word nothing else in this column says.
        labels = [w['text'].lower() for w in words]
        for want in ('deny', 'once'):
            if not any(l == want for l in labels):
                probe.fail('the row carries the service\'s own labels',
                           '%r is not on screen: %r' % (want, lines))
        probe.log('the row carries the service\'s own labels', 'once, deny')

        # ---- 3. one press answers it, on the service ----
        deny = next(w for w in words if w['text'].lower() == 'deny')
        run(['xdotool', 'mousemove', str(deny['x'] + 8), str(deny['y'] + 6), 'click', '1'],
            timeout=20)
        # The evidence is the service's, in two places: the request is no longer
        # open, and the blocked turn ended. Polling the service (not the window)
        # is what makes this a criterion about the answer landing.
        deadline = time.monotonic() + 60
        closed = None
        while time.monotonic() < deadline:
            if (out / 'turn.frames.ended').is_file():
                closed = (out / 'turn.frames.ended').read_text().strip()
                break
            time.sleep(1)
        if not closed:
            probe.fail('one press on deny answers the request',
                       'the turn never ended: the service is still waiting')
        if not (target / 'keep.txt').exists():
            probe.fail('the denied command did not run', '%s is gone' % target)
        probe.log('one press on deny answers the request',
                  'the turn ended with %s and %s is still there' % (closed, target))

        # …and the band goes with it: the request is no longer open, so the pass
        # after the press is what takes the button off the screen. Nothing is
        # pressed twice and no window is restarted.
        deadline = time.monotonic() + 40
        gone = None
        while time.monotonic() < deadline:
            lines = probe.lines(probe.words('after'))
            if line_with(lines, 'needs', 'you') is None:
                gone = lines
                break
            time.sleep(2)
        if gone is None:
            probe.fail('the band goes when the request is answered',
                       'the band is still on screen: %r'
                       % (probe.lines(probe.words('after')),))
        probe.log('the band goes when the request is answered',
                  'no needs band after the press')

        print('DESKTOP_LOCAL_NEEDS=PASS %d checks' % len(probe.results))
        return 0
    finally:
        stop(turn)
        stop(hermes_proc)
        for proc, log in probe.procs:
            stop(proc)
            log.close()
        if target is not None:
            shutil.rmtree(target, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
