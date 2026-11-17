#!/usr/bin/env python3
"""F1: drive the real Linux window against an already running Hermes service.

Requires Xvfb, xdotool, ImageMagick import, tesseract and xclip. Creates one real
session and sends two model turns. Never starts/stops Hermes or edits its files.
The token is read in memory; screenshots, sanitized logs and API proof go to
--output (a new directory). Coordinates assume the app's default 1100x800 size
and GTK X11 at scale 1. This is deliberately separate from web/fakehub smoke.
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
import tempfile
import time
import urllib.parse
import urllib.request


def run(argv, **kwargs):
    return subprocess.run(argv, check=True, text=True, capture_output=True,
                          timeout=15, **kwargs).stdout


def stop(process):
    if process.poll() is None:
        os.killpg(process.pid, signal.SIGTERM)
        try:
            process.wait(timeout=3)
        except subprocess.TimeoutExpired:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait()


def until(action, description, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = action()
        if result:
            return result
        time.sleep(.5)
    raise RuntimeError('timed out: ' + description)


class Window:
    def __init__(self, args, env, token, url, name):
        self.args, self.token, self.name = args, token, name
        self.env = dict(env, ROOST_HERMES_URL=url, ROOST_HERMES_TOKEN=token,
                        ROOST_HERMES_AUTH='token')

    def __enter__(self):
        self.logpath = self.args.output / (self.name + '.log')
        self.log = self.logpath.open('w')
        self.process = subprocess.Popen([str(self.args.binary)], env=self.env,
                                        stdout=self.log, stderr=self.log,
                                        start_new_session=True)
        return self

    def __exit__(self, *_):
        stop(self.process)
        self.log.close()
        self.logpath.write_text(self.logpath.read_text().replace(self.token, '[redacted]'))

    def click(self, x, y):
        run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)

    def capture(self, name):
        if self.process.poll() is not None:
            raise RuntimeError('desktop exited; see ' + str(self.logpath))
        image = self.args.output / (name + '.png')
        run(['import', '-window', 'root', str(image)], env=self.env)
        return image

    def words(self, image):
        raw = run(['tesseract', str(image), 'stdout', '--psm', '11', 'tsv'])
        # OCR text can contain a lone quote; TSV does not quote its cells.
        return list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))

    def see(self, name, phrase, occurrences=1):
        wanted = re.sub(r'\W', '', phrase).lower()

        def visible():
            image = self.capture(name)
            text = ' '.join(w['text'] for w in self.words(image))
            return re.sub(r'\W', '', text).lower().count(wanted) >= occurrences

        until(visible, 'window shows ' + phrase)
        print('ok screenshot ' + str(self.args.output / (name + '.png')), flush=True)

    def send(self, text, name):
        self.click(500, 740)
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '10', text], env=self.env)
        self.see(name, text)
        self.click(1051, 798)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--url', default='http://127.0.0.1:9119')
    parser.add_argument('--token-file', type=Path,
                        default=Path.home() / '.hermes/secrets/dashboard-session-token')
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    args.output = args.output.resolve()
    url = urllib.parse.urlsplit(args.url)
    if url.username or url.password or url.query or url.fragment:
        parser.error('--url must not contain credentials, query or fragment')
    for executable in ['Xvfb', 'xdotool', 'import', 'convert', 'tesseract', 'xclip']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    token = args.token_file.read_text().strip()
    if not token:
        parser.error('empty token file')
    args.output.mkdir(parents=True, exist_ok=False)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(route):
        request = urllib.request.Request(args.url.rstrip('/') + route,
                                         headers={'Authorization': 'Bearer ' + token})
        with opener.open(request, timeout=10) as response:
            return json.load(response)

    rows = api('/api/sessions?limit=1')
    print('ok real Hermes REST: total=' + str(rows['total']), flush=True)
    marker = 'ROOSTDESKTOP' + str(int(time.time()))
    first, second = marker + 'FIRST', marker + 'SECOND'

    with tempfile.TemporaryDirectory(prefix='roost-desktop-') as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=scratch, GDK_BACKEND='x11', GDK_SCALE='1',
                   GDK_DPI_SCALE='1')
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
            with Window(args, env, token, args.url, 'desktop') as window:
                window.see('01-connected', 'Pick a session')
                window.click(155, 86)
                window.see('02-new', 'New session in')
                window.send('Reply with exactly: ' + first, '03-first-input')

                def find_session():
                    sessions = api('/api/sessions?limit=100')['sessions']
                    for row in sessions:
                        if first in str(row.get('title', '')) or first in str(row.get('preview', '')):
                            return row['id']

                sid = until(find_session, 'new session in real REST list', 120)
                route = '/api/sessions/' + urllib.parse.quote(sid, safe='') + '/messages'

                def replied(expected):
                    messages = api(route)['messages']
                    return messages if any(m['role'] == 'assistant' and
                                           m.get('content', '').strip() == expected
                                           for m in messages) else None

                until(lambda: replied(first), 'first persisted assistant reply', 120)
                window.see('04-first-reply', first, 2)
                # Leave the transcript, then explicitly select our new list row.
                window.click(155, 86)
                window.see('05-left-transcript', 'New session in')
                window.click(135, 245)
                window.see('06-reopened-transcript', first, 2)
                window.send('Reply with exactly: ' + second, '07-resume-input')
                messages = until(lambda: replied(second), 'resumed persisted reply', 120)
                window.see('08-resumed-reply', second, 2)
                # Capture count at higher contrast: GTK's tiny metadata is faint.
                screenshot = window.capture('09-refreshed-sidebar')
                run(['convert', str(screenshot), '-crop', '260x95+5+200',
                     '-resize', '300%', '-colorspace', 'gray', '-auto-level',
                     str(args.output / 'sidebar-detail.png')])
                detail = run(['tesseract', str(args.output / 'sidebar-detail.png'),
                              'stdout', '--psm', '6'])
                if not re.search(r'4\s+msgs', detail):
                    raise RuntimeError('sidebar did not show 4 msgs after resumed turn: ' + detail)
                proof = {'session_id': sid, 'messages': [
                    {'role': m['role'], 'content': m.get('content')}
                    for m in messages if m['role'] in ('user', 'assistant')]}
                (args.output / 'api-proof.json').write_text(json.dumps(proof, indent=2))
                print('ok real session ' + sid + ': two persisted replies; sidebar 4 msgs', flush=True)

            # Reserve a non-listening port: real connection refused, no fake server.
            with socket.socket() as closed_port:
                closed_port.bind(('127.0.0.1', 0))
                port = closed_port.getsockname()[1]
                with Window(args, env, 'invalid-probe-token',
                            'http://127.0.0.1:' + str(port), 'offline') as window:
                    window.see('10-offline-repair', 'Connect to Hermes')
                    # Default window, loopback URL and five-digit ephemeral
                    # port: click the actual Copy button. Its low-contrast text
                    # is not reliably recognized by OCR; clipboard is the proof.
                    window.click(1001, 496)
                    command = run(['xclip', '-selection', 'clipboard', '-o'], env=window.env)
                    expected = "HERMES_DASHBOARD_SESSION_TOKEN='<your-token>' hermes serve --skip-build --port " + str(port)
                    if command != expected:
                        raise RuntimeError('clipboard repair command differs from expected')
                    run(['bash', '-n'], input=command)
                    # Evaluate assignment without launching Hermes. bash -n
                    # alone accepts an unquoted <placeholder> as redirection.
                    result = run(['bash', '-c',
                                  'hermes() { printf "%s" "$HERMES_DASHBOARD_SESSION_TOKEN"; }; ' + command],
                                 cwd=scratch)
                    if result != '<your-token>':
                        raise RuntimeError('shell did not preserve token placeholder')
                    (args.output / 'clipboard.txt').write_text(command + '\n')
                    print('ok offline: Copy returns shell-valid repair command (placeholder only)', flush=True)
        finally:
            stop(xvfb)
    print('DESKTOP_HERMES_SMOKE=PASS; all probe processes stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
