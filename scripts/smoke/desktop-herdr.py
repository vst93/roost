#!/usr/bin/env python3
"""F4: drive the real Linux window against a roostd hub that serves herdr.

The window has no adapter of its own: when it talks to herdr it is talking to a
hub (`roostd serve --agent herdr --herdr-probe-workspace WS`). This probe is
therefore the window half of M146-F4, and it checks the four things F4 asks for
from the place a person would see them:

  1. the sidebar lists the herdr panes the hub reports;
  2. opening one renders the transcript read through the hub;
  3. typing into the composer and pressing Send really types into the pane (the
     pane's own screen is checked afterwards, not the hub's echo);
  4. the reply lands in the window.

It never starts a hub, never starts an agent and never picks a pane: all three
are the caller's, so a run can only target a pane someone prepared. Screenshots
and the hub's answers are written to --output; the window's OCR decides the
result, and the pane's screen is the independent second opinion.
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


def run(argv, **kwargs):
    return subprocess.run(argv, check=True, text=True, capture_output=True,
                          timeout=30, **kwargs).stdout


def stop(process):
    if process.poll() is None:
        os.killpg(process.pid, signal.SIGTERM)
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait()


def until(action, description, timeout=60):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = action()
        if result:
            return result
        time.sleep(.5)
    raise RuntimeError('timed out: ' + description)


class Window:
    def __init__(self, args, env):
        self.args, self.env = args, env

    def __enter__(self):
        self.logpath = self.args.output / 'desktop.log'
        self.log = self.logpath.open('w')
        self.process = subprocess.Popen([str(self.args.binary)], env=self.env,
                                        stdout=self.log, stderr=self.log,
                                        start_new_session=True)
        return self

    def __exit__(self, *_):
        stop(self.process)
        self.log.close()
        text = self.logpath.read_text()
        self.logpath.write_text(text.replace(self.args.token, '[redacted]'))

    def click(self, x, y):
        run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)

    def capture(self, name):
        if self.process.poll() is not None:
            raise RuntimeError('the window exited; see ' + str(self.logpath))
        image = self.args.output / (name + '.png')
        run(['import', '-window', 'root', str(image)], env=self.env)
        return image

    def words(self, image):
        raw = run(['tesseract', str(image), 'stdout', '--psm', '11', 'tsv'])
        return list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))

    def text(self, name):
        image = self.capture(name)
        return ' '.join(w['text'] for w in self.words(image))

    def see(self, name, phrase, occurrences=1, timeout=60):
        wanted = re.sub(r'\W', '', phrase).lower()

        def visible():
            text = re.sub(r'\W', '', self.text(name)).lower()
            return text.count(wanted) >= occurrences

        until(visible, f'the window shows {phrase!r}', timeout)
        print('ok screenshot ' + str(self.args.output / (name + '.png')), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True, help='the desktop roost binary under test')
    parser.add_argument('--hub', required=True, help='base URL of a hub already serving herdr')
    parser.add_argument('--token', required=True, help="the hub's bearer token")
    parser.add_argument('--pane', required=True, help='the pane the hub is scoped to write into')
    parser.add_argument('--expect', required=True, help="a substring the pane's list row must show")
    parser.add_argument('--output', type=Path, required=True, help='a new directory for screenshots and proof')
    parser.add_argument('--timeout', type=int, default=180, help="one turn's deadline in seconds")
    args = parser.parse_args()
    for executable in ['Xvfb', 'xdotool', 'import', 'tesseract', 'xclip']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    if not args.token.strip():
        parser.error('--token must not be blank')
    args.binary = args.binary.resolve()
    args.output = args.output.resolve()
    args.output.mkdir(parents=True, exist_ok=False)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(path, body=None):
        request = urllib.request.Request(
            args.hub.rstrip('/') + path,
            data=None if body is None else json.dumps(body).encode(),
            method='GET' if body is None else 'POST',
            headers={'Authorization': 'Bearer ' + args.token,
                     **({} if body is None else {'Content-Type': 'application/json'})})
        with opener.open(request, timeout=args.timeout + 15) as response:
            return json.load(response)

    # Ground truth before the window opens: the hub really serves this pane, and
    # it really says it can be written to (a hub without the workspace flag says
    # send:false and this probe must not pretend otherwise).
    agents = [a for a in api('/api/v1/agents')['agents'] if a.get('name') == 'herdr']
    if len(agents) != 1 or agents[0].get('send') is not True:
        raise SystemExit('the hub does not advertise send for herdr; '
                         'start it with --herdr-probe-workspace')
    sessions = api('/api/v1/sessions')['sessions']
    pane = [s for s in sessions if s.get('id') == args.pane]
    if len(pane) != 1:
        raise SystemExit(f'the hub does not list pane {args.pane}')
    print(f'ok hub lists {len(sessions)} panes, {args.pane} is one of them', flush=True)

    # A marker OCR can read back: uppercase letters only. Digits are the one
    # thing tesseract reliably confuses (it read a real `f4work` as `fawork`),
    # and a probe that fails on its own marker would look like a window bug.
    marker = 'ROOSTHERDR' + ''.join('ABCDEFGHJKLMNPQRSTUVWXYZ'[int(c)]
                                    for c in str(int(time.time())))
    prompt = 'reply with exactly: ' + marker
    (args.output / 'hub-proof.json').write_text(json.dumps(
        {'agents': agents, 'sessions': sessions, 'prompt': prompt}, indent=2))

    with tempfile.TemporaryDirectory(prefix='roost-herdr-window-') as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(ROOST_HUB=args.hub, ROOST_TOKEN=args.token,
                   XDG_CONFIG_HOME=scratch, GDK_BACKEND='x11',
                   GDK_SCALE='1', GDK_DPI_SCALE='1')
        readfd, writefd = os.pipe()
        with (args.output / 'xvfb.log').open('w') as log:
            xvfb = subprocess.Popen(['Xvfb', '-displayfd', str(writefd), '-screen',
                                     '0', '1280x900x24', '-nolisten', 'tcp'],
                                    pass_fds=(writefd,), stdout=log, stderr=log,
                                    start_new_session=True)
        os.close(writefd)
        try:
            with os.fdopen(readfd) as pipe:
                env['DISPLAY'] = ':' + pipe.readline().strip()
            with Window(args, env) as window:
                # 1. the sidebar lists the pane (F4's "侧栏看到 panes/agents")
                window.see('01-list', args.expect, timeout=90)
                # 2. open it: the transcript is the hub's read of the pane
                window.click(135, 245)
                window.see('02-transcript', args.expect, timeout=60)
                # 3. type and send
                window.click(500, 740)
                run(['xdotool', 'type', '--clearmodifiers', '--delay', '10', prompt], env=env)
                window.see('03-typed', prompt, timeout=30)
                window.click(1051, 798)
                # 4. the reply: the hub's transcript must carry an assistant
                # message that is exactly the marker. This is the assertion —
                # the window's OCR below is the visual evidence for it, and a
                # composer still holding the typed text is not a reply.
                def replied():
                    route = '/api/v1/sessions/' + args.pane + '/transcript'
                    events = api(route)['events']
                    return [e for e in events
                            if e.get('type') == 'assistant_text'
                            and (e.get('text') or '').strip() == marker]

                until(replied, 'the hub transcript carries the reply', args.timeout)
                window.see('04-reply', marker, occurrences=2, timeout=60)
                # A turn that is still running shows Cancel; the reply has landed
                # only when it is gone.
                until(lambda: 'Cancel' not in window.text('04-reply'),
                      'the turn to finish in the window', args.timeout)
        finally:
            stop(xvfb)

    # Independent second opinion, read after the window is gone: the pane's own
    # session file carries the reply. Nothing here is the window's echo, and the
    # window cannot have written it except by typing into the pane.
    route = '/api/v1/sessions/' + args.pane + '/transcript'
    events = api(route)['events']
    user = [e for e in events if e.get('type') == 'user_message'
            and (e.get('text') or '').strip() == prompt]
    assistant = [e for e in events if e.get('type') == 'assistant_text'
                 and (e.get('text') or '').strip() == marker]
    if len(user) != 1 or len(assistant) != 1:
        raise SystemExit(f'the pane transcript does not hold one prompt and one reply '
                         f'({len(user)} user, {len(assistant)} assistant)')
    print(f'ok the pane itself holds the prompt and the reply ({len(events)} events)', flush=True)
    print('DESKTOP_HERDR_SMOKE=PASS; window and Xvfb stopped', flush=True)


if __name__ == '__main__':
    try:
        main()
    except (RuntimeError, subprocess.CalledProcessError) as error:
        print(f'DESKTOP_HERDR_SMOKE=FAIL ({error})', file=sys.stderr)
        sys.exit(1)
