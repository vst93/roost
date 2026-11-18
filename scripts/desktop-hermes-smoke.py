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
import random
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


def find_or_none(window, needle, crop):
    """find_text, but "not on screen yet" is None rather than an error."""
    try:
        return window.find_text(needle, crop)
    except RuntimeError:
        return None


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

    def size(self):
        """The screenshot's size: the probe's coordinate space."""
        if not hasattr(self, '_size'):
            image = self.capture('probe-size')
            out = run(['identify', '-format', '%w %h', str(image)])
            self._size = tuple(int(v) for v in out.split())
        return self._size

    def height(self):
        return self.size()[1]

    def width(self):
        return self.size()[0]

    def words(self, image):
        raw = run(['tesseract', str(image), 'stdout', '--psm', '11', 'tsv'])
        # OCR text can contain a lone quote; TSV does not quote its cells.
        return list(csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE))

    def see(self, name, phrase, occurrences=1, timeout=30):
        wanted = re.sub(r'\W', '', phrase).lower()

        def visible():
            image = self.capture(name)
            text = ' '.join(w['text'] for w in self.words(image))
            return re.sub(r'\W', '', text).lower().count(wanted) >= occurrences

        # A model's reply is not on screen in 30s on a busy machine: the wait for
        # one gets a real budget (the API wait beside it already has 120s), while
        # a UI transition keeps the short one so a broken click fails fast.
        until(visible, 'window shows ' + phrase, timeout)
        print('ok screenshot ' + str(self.args.output / (name + '.png')), flush=True)

    def find_word(self, word, crop, scale=4, psm='11'):
        """The word's centre, found by OCR of a crop of the screen.

        Coordinates come from the screen rather than from this file: the rows a
        probe clicks move when the transcript above them grows, which is exactly
        how the old constants broke (docs/M153-S1.md §3).
        """
        image = self.capture('probe-' + re.sub(r'\W', '', word)[:12])
        x, y, w, h = crop
        cut = self.args.output / (image.stem + '-crop.png')
        run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x, y), '+repage',
             '-resize', '%d%%' % (scale * 100), '-colorspace', 'gray', '-auto-level',
             str(cut)])
        raw = run(['tesseract', str(cut), 'stdout', '--psm', psm, 'tsv'])
        wanted = re.sub(r'\W', '', word).lower()
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t',
                                  quoting=csv.QUOTE_NONE):
            text = re.sub(r'\W', '', (row.get('text') or '')).lower()
            # A row's title is drawn with an ellipsis when it is long, and the
            # ellipsis is a separate "word" to tesseract: a token that *starts*
            # with what we are looking for is that row.
            if text != wanted and not (len(text) >= 8 and wanted.startswith(text)):
                continue
            left = int(row['left']) // scale + x
            top = int(row['top']) // scale + y
            return (left + int(row['width']) // scale // 2,
                    top + int(row['height']) // scale // 2)
        raise RuntimeError('the window does not show %r' % word)

    def find_text(self, needle, crop, scale=4, psm='11'):
        """The centre of the first OCR word that *contains* needle.

        Reads the crop twice — as it is, and inverted — because the sidebar's
        placeholder and metadata are drawn in the dimmest text token, which
        tesseract finds on a white background far more reliably than on a black
        one. A word is on screen if either reading found it.

        Used for session rows (whose title is the session's own first message,
        truncated with an ellipsis) and for the search field's placeholder: the
        needle is a fragment, not the whole label.
        """
        image = self.capture('probe-' + re.sub(r'\W', '', needle)[:12])
        x, y, w, h = crop
        wanted = re.sub(r'\W', '', needle).lower()
        base = self.args.output / (image.stem + '-crop.png')
        run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x, y), '+repage',
             '-resize', '%d%%' % (scale * 100), '-colorspace', 'gray',
             str(base)])
        for suffix, extra in (('', ['-auto-level']), ('-inv', ['-negate', '-normalize'])):
            cut = self.args.output / (image.stem + suffix + '-crop.png')
            run(['convert', str(base)] + extra + [str(cut)])
            raw = run(['tesseract', str(cut), 'stdout', '--psm', psm, 'tsv'])
            for row in csv.DictReader(io.StringIO(raw), delimiter='\t',
                                      quoting=csv.QUOTE_NONE):
                text = re.sub(r'\W', '', (row.get('text') or '')).lower()
                if wanted not in text:
                    continue
                left = int(row['left']) // scale + x
                top = int(row['top']) // scale + y
                return (left + int(row['width']) // scale // 2,
                        top + int(row['height']) // scale // 2)
        raise RuntimeError('the window does not show %r' % needle)

    def open_by_search(self, marker, sidebar):
        """Find a session by asking the sidebar's search, and open it.

        A new session is not near the top of the list: the sidebar groups by
        status (needs you, working, done, idle) and this machine has a hundred
        sessions, so the group a finished session lands in can be below the fold
        — and a probe that scrolls is a probe that guesses how far. The search
        field is the index's own answer to "where is it", and it is how a person
        finds one session among a hundred too.
        """
        field = self.find_text('Search', (sidebar[0], sidebar[1], sidebar[2], 60))
        self.click(*field)
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '10', marker],
            env=self.env)
        run(['xdotool', 'key', 'Return'], env=self.env)

        # The results start under the field, and the field now contains the
        # marker too: reading from the field down would find the query, not the
        # hit, and clicking that only refocuses the field.
        results = (sidebar[0], sidebar[1] + 70, sidebar[2], sidebar[3] - 70)

        def hit():
            try:
                return self.find_text(marker, results)
            except RuntimeError:
                return None

        row = until(hit, 'the search hit for ' + marker, 60)
        print('ok search found the session row for %r' % marker, flush=True)
        self.click(*row)

    def composer_field(self):
        """Where to click to type: the composer's text field.

        Found from the send circle rather than typed as a number. The circle is
        measured (accent_disc), and the field is the same box: the circle sits at
        the composer's bottom-right corner, 12 points in, and the field is the
        row above it. That anchor is why this survives the chip that appears when
        a session is selected and the error line a failed turn adds — the old
        probe's constant (500, 740) did not, and typed into the gap between
        controls (docs/M153-S1.md §3).
        """
        x, y = self.accent_disc()
        return x - 200, y - 52

    def accent_disc(self):
        """The send circle's centre, measured on the screen.

        The circle is the one accent-colored *disc* in the composer's corner:
        on this probe's theme the accent is near-white and colorless, and the
        other near-white things in that corner are text glyphs (thin) and the
        window frame's border (a line across the whole window). So the accent
        mask is cut into connected components and the disc is the one whose box
        is a 24–40 point square — the circle is 32 points across.

        It is measured rather than typed because the composer moves: a chip
        appears when a session is selected and an error line when a turn failed.
        The constants this probe used before (docs/M153-S1.md §3) are why F1 had
        stopped passing.
        """
        image = self.capture('probe-send')
        width, height = self.size()
        x0, y0 = width // 2, height // 2
        w, h = width - x0, height - y0
        raw = run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x0, y0),
                   '+repage', 'txt:-'])
        accent = set()
        for line in raw.splitlines()[1:]:
            if ':' not in line or '#' not in line:
                continue
            pos, rest = line.split(':', 1)
            hexv = rest.split('#')[1][:6]
            r, g, b = (int(hexv[i:i + 2], 16) for i in (0, 2, 4))
            if min(r, g, b) >= 0xD0 and max(r, g, b) - min(r, g, b) <= 0x12:
                accent.add(tuple(int(v) for v in pos.split(',')))
        found = []
        seen = set()
        for start_px in accent:
            if start_px in seen:
                continue
            stack, blob = [start_px], []
            seen.add(start_px)
            while stack:
                px = stack.pop()
                blob.append(px)
                for step in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                    nxt = (px[0] + step[0], px[1] + step[1])
                    if nxt in accent and nxt not in seen:
                        seen.add(nxt)
                        stack.append(nxt)
            xs = [p[0] for p in blob]
            ys = [p[1] for p in blob]
            box = (min(xs), min(ys), max(xs), max(ys))
            if 24 <= box[2] - box[0] + 1 <= 40 and 24 <= box[3] - box[1] + 1 <= 40:
                found.append(box)
        if len(found) != 1:
            raise RuntimeError('expected one 32-point accent disc, found %d: %r'
                               % (len(found), found))
        box = found[0]
        return (box[0] + box[2]) // 2 + x0, (box[1] + box[3]) // 2 + y0

    def field_has(self, needle, band=None):
        """Whether the composer's field shows needle.

        The draft is checked where it is typed, not by finding the whole
        sentence somewhere on screen: a long prompt is drawn across several lines
        in a 15px body face, and tesseract drops a character of it ("SECOND"
        came back "SECONEPLY"). The marker is short and stands alone in the
        field's first line, so it reads reliably.
        """
        if band is None:
            # The composer's own box: from the transcript's left edge to the
            # window's right, and up from the circle's row.
            _, y = self.accent_disc()
            width, _ = self.size()
            band = (264, max(0, y - 96), width - 264, 110)
        try:
            self.find_text(needle, band)
            return True
        except RuntimeError:
            return False

    def send(self, text, name, expect):
        self.click(*self.composer_field())
        run(['xdotool', 'type', '--clearmodifiers', '--delay', '10', text], env=self.env)
        until(lambda: self.field_has(expect), 'the draft in the composer', 30)
        self.capture(name)
        print('ok the composer holds %r' % expect, flush=True)
        self.click(*self.accent_disc())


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
    # Letters only, and short enough to fit a session row without an ellipsis:
    # OCR reads a run of digits unreliably ("55" came back "SS"), and the probe
    # finds the row again by reading the screen (the reopen step below).
    # The alphabet leaves out the letters tesseract confuses in this face at
    # 15px: J/U ("CLJL" read back "CLUL"), I/1/l, O/0, and V/Y.
    marker = 'ROOST' + ''.join(random.choice('ABCDEFGHKLMNPRSTWX')
                               for _ in range(4))
    first, second = marker + 'FIRST', marker + 'SECOND'
    # The marker leads the prompt: a session row's title is the session's first
    # message, truncated with an ellipsis at about 22 characters, so a marker at
    # the end of the prompt is never drawn — and then the probe cannot find the
    # row it just created (it looks for that row again below, to reopen it).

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
                window.send(first + ': reply with exactly ' + first, '03-first-input',
                            expect=first)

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
                window.see('04-first-reply', first, 2, timeout=150)
                # Leave the transcript, then explicitly select our new list row —
                # found by reading it in the sidebar, not by a typed coordinate:
                # the row's height follows the list above it.
                window.click(155, 86)
                window.see('05-left-transcript', 'New session in')
                # The list is manual (no timers): Refresh is how a person makes
                # the session that just answered appear in it.
                window.click(*window.find_word('Refresh', (0, 60, 264, 60)))
                # The list arrives from the service: wait for the row to be on
                # screen instead of reading the frame the click happened in.
                # Found through the sidebar's own search: the row's title is the
                # session's first message truncated with an ellipsis, so the
                # needle is the marker inside it.
                window.open_by_search(marker, (0, 150, 264, 640))
                window.see('06-reopened-transcript', first, 2, timeout=150)
                window.send(second + ': reply with exactly ' + second, '07-resume-input',
                            expect=second)
                messages = until(lambda: replied(second), 'resumed persisted reply', 120)
                window.see('08-resumed-reply', second, 2, timeout=150)
                # The message count is the row's own metadata. Leave the search
                # first (its results carry no count), then read the sidebar: the
                # session that just answered is the newest one, so its row is the
                # list's first — and it is the only one with four messages.
                window.click(*window.find_text('Clear', (0, 150, 264, 60)))
                time.sleep(0.6)
                screenshot = window.capture('09-refreshed-sidebar')
                run(['convert', str(screenshot), '-crop', '264x420+0+150', '+repage',
                     '-resize', '300%', '-colorspace', 'gray', '-auto-level',
                     str(args.output / 'sidebar-detail.png')])
                detail = run(['tesseract', str(args.output / 'sidebar-detail.png'),
                              'stdout', '--psm', '6'])
                counts = re.findall(r'(\d+)\s*msgs', detail)
                if not counts or counts[0] != '4':
                    raise RuntimeError('the sidebar\'s first row does not say 4 msgs: '
                                       + detail[:400])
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
                    # Click the actual Copy button, found on the screen rather
                    # than at a typed coordinate (the pane's layout follows the
                    # port's width). Its low-contrast text is not reliably
                    # recognized; the clipboard is the proof.
                    window.click(*window.find_text('Copy', (264, 60, 836, 700)))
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
