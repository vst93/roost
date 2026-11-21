#!/usr/bin/env python3
"""U4: the other half of "needs you, first" — the banner.

The experience axis' first item (docs/POSITIONING.md §1) is "待响应项自动升顶并给通知".
U2 built the ordering and said in as many words that the notification is its own
round (docs/M191-U2.md §4.1). This probe takes the real window and reads what it
told the system's notification server — not a mock of roost: the app talks to
`org.freedesktop.Notifications` exactly as it would talk to GNOME's own server
(asuka@v0.2.12/platform/linux/src/notify.c: the path a binary without a desktop
file takes, which is what `asuka build -p linux` produces).

Five claims, each with its own window on its own session bus:

  1. a hub with nothing waiting, and a window opened on it, is told nothing —
     a quiet hub must not produce a banner every time the window redraws;
  2. a request that arrives while the window is open is announced once, with the
     session's own title in the body;
  3. the same need is not announced again by later frames (the feed pushes more
     than one frame per event);
  4. a tap on the banner opens the conversation it was about;
  5. a window opened on a hub that *already* has a request waiting announces
     nothing: what was waiting before the window opened is not news, and a client
     that announced it would banner the same approval at every launch.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the notification server is this probe's own
(so no banner reaches the user's desktop either).
"""

import argparse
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


def run(argv, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(argv, capture_output=True, text=True,
                          timeout=kwargs.pop('timeout', 120), **kwargs).stdout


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
    def __init__(self, out, repo, asuka, binary):
        self.out, self.repo, self.asuka, self.binary = out, repo, asuka, binary
        self.token = 'u4-' + str(os.getpid())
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

    def ocr(self, name):
        """The whole window as text: the conversation header is not in the sidebar."""
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        big = self.out / (name + '.ocr.png')
        run(['convert', str(path), '-resize', '200%', str(big)], timeout=30)
        text = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '3'], timeout=60)
        (self.out / (name + '.txt')).write_text(text)
        return text

    def settings(self, port, theme='black'):
        path = self.out / 'config/roost/settings.json'
        path.write_text(json.dumps({'hub': {'url': 'http://127.0.0.1:%d' % port,
                                            'token': self.token},
                                    'ui': {'theme': theme}}))
        os.chmod(path, 0o600)

    def launch(self, name, bus_dir):
        """One window, on a session bus of its own, with the server on that bus."""
        bus_dir.mkdir(parents=True, exist_ok=True)
        (bus_dir / 'notify.jsonl').write_text('')
        server = Path(__file__).resolve().parent / 'notify-server.py'
        script = ('python3 %s --out %s & sleep 1; exec %s'
                  % (server, bus_dir, self.binary))
        log = (self.out / (name + '.log')).open('w')
        proc = subprocess.Popen(['dbus-run-session', '--', 'sh', '-c', script],
                                env=self.env, stdout=log, stderr=log, start_new_session=True)
        self.procs.append((proc, log))
        return bus_dir / 'notify.jsonl'

    def notices(self, path):
        lines = [l for l in path.read_text().splitlines() if l.strip()]
        return [json.loads(l) for l in lines]

    def wait_notices(self, path, count, timeout=30):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if len(self.notices(path)) >= count:
                return self.notices(path)
            time.sleep(.5)
        return self.notices(path)

    def close_window(self):
        if not self.procs:
            return
        proc, log = self.procs.pop()
        stop(proc)
        log.close()
        deadline = time.monotonic() + 10
        while self.window() and time.monotonic() < deadline:
            time.sleep(.2)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u4-'))
    out.mkdir(parents=True, exist_ok=True)
    repo = Path(__file__).resolve().parents[2]
    probe = Probe(out, repo, args.asuka, None)
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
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
        probe.binary = str(binary)
        probe.log('the window builds', archives[-1].name)

        # ---- 1. a quiet hub tells the person nothing ----
        port = 8483
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2', '--no-pending'],
                    'fakehub')
        probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port, 'the hub answers')
        probe.settings(port)
        first = probe.launch('window-quiet', out / 'bus-quiet')
        time.sleep(7)
        probe.place()
        quiet = probe.notices(first)
        if quiet:
            probe.fail('a hub with nothing waiting says nothing',
                       '%d notification(s): %r' % (len(quiet), quiet))
        # The list is on screen — silent because nothing waits, not because the
        # window failed to load.
        if 'deploy the staging build' not in probe.ocr('quiet-window'):
            probe.fail('a hub with nothing waiting says nothing',
                       'the list is not on screen either')
        probe.log('a hub with nothing waiting says nothing', '0 notifications, list on screen')

        # ---- 2. a request that arrives now is announced once ----
        probe.emit(port, {'what': 'blocked', 'session_id': 'fx-1-q1',
                          'request_id': 'u4-arrive', 'prompt': 'may I run the deploy?'})
        got = probe.wait_notices(first, 1, timeout=40)
        if len(got) != 1:
            probe.fail('a request that arrives is announced once',
                       '%d notification(s): %r' % (len(got), got))
        n = got[0]
        if n['summary'] != 'Needs you':
            probe.fail('a request that arrives is announced once', 'summary %r' % (n['summary'],))
        if 'quiet session 1' not in n['body']:
            probe.fail('a request that arrives is announced once',
                       'the body does not name the session: %r' % (n['body'],))
        probe.log('a request that arrives is announced once',
                  '%r / %r' % (n['summary'], n['body']))

        # ---- 3. later frames do not announce it again ----
        #
        # The feed pushes a status frame and the hub re-answers the list; a client
        # that announced on every frame would banner the same approval every two
        # seconds.
        time.sleep(10)
        again = probe.notices(first)
        if len(again) != 1:
            probe.fail('the same need is not announced twice',
                       '%d notification(s): %r' % (len(again), again))
        probe.log('the same need is not announced twice', '1 notification after 10s')

        # ---- 4. a tap opens the conversation it was about ----
        (out / 'bus-quiet/tap').write_text(str(n['id']))
        opened = None
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline:
            time.sleep(1.5)
            text = probe.ocr('after-tap')
            if re.search(r'back to sessions', text, re.I):
                opened = text
                break
        if opened is None:
            probe.fail('a tap opens the conversation', 'the window still shows the list')
        probe.log('a tap opens the conversation', 'the conversation header is on screen')

        # ---- 5. what was waiting before the window opened is not news ----
        probe.close_window()
        probe.emit(port, {'what': 'blocked', 'session_id': 'fx-1-q2', 'request_id': 'u4-already',
                          'prompt': 'may I run the tests?'})
        waiting = probe.wait_json('http://127.0.0.1:%d/api/v1/approvals' % port,
                                  'the map answers')
        if waiting['count'] == 0:
            probe.fail('what was already waiting is not news', 'the fixture has nothing pending')
        second = probe.launch('window-waiting', out / 'bus-waiting')
        time.sleep(9)
        probe.place()
        early = probe.notices(second)
        if early:
            probe.fail('what was already waiting is not news',
                       '%d notification(s) for a request that was waiting when the window opened: %r'
                       % (len(early), early))
        # And a genuinely new one still arrives on this window: silence about the
        # old one is not silence about everything.
        probe.emit(port, {'what': 'blocked', 'session_id': 'fx-1-q1', 'request_id': 'u4-later',
                          'prompt': 'may I run the deploy?'})
        later = probe.wait_notices(second, 1, timeout=40)
        if len(later) != 1:
            probe.fail('what was already waiting is not news',
                       'the new request was not announced either: %r' % (later,))
        probe.log('what was already waiting is not news',
                  '0 at open, 1 for the request that arrived after')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(probe.results, indent=2))
        print('U4=PASS %d checks' % len(probe.results), flush=True)
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()


if __name__ == '__main__':
    main()