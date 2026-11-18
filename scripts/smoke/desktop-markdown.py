#!/usr/bin/env python3
"""S1: the real window renders a real model's Markdown — before and after.

The defect this proves fixed (docs/M153-S1.md): a message was drawn as plain
text, so a reply that opened with "## Summary" showed the hashes. The probe
sends one real turn to the `hermes serve` on this machine, asks the model for a
fixed Markdown sample, and then opens the same session in two windows:

  * `--before` (a binary built from the commit before S1) must show the syntax;
  * `--binary` (the build under test) must show the words and no syntax.

Both screenshots are OCR'd, so the result is what a person sees, not what the
REST API returned. The API's copy of the reply is checked first, so a model that
did not answer in Markdown fails the probe instead of passing it silently.

It never starts or stops Hermes and never writes outside --output: the token is
read in memory and redacted from the logs.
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
import urllib.parse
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


def until(action, description, timeout=120):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = action()
        if result:
            return result
        time.sleep(.5)
    raise RuntimeError('timed out: ' + description)


# The reply the model is asked to write, and what each build must show.
SAMPLE = (
    '## Summary\n\n'
    'Probe **bold**, *italic*, `code` and a [link](https://example.test).\n\n'
    '> quoted line\n\n'
    '- one thing\n'
    '- [x] done\n'
    '- [ ] todo\n\n'
    '| alpha | beta |\n'
    '|---|---|\n'
    '| 1 | 2 |\n\n'
    '```sh\necho hello-from-markdown\n```\n'
)
# What the words are, once the syntax is gone. OCR mangles punctuation
# ("fmt.Println" came back as "fmt Printin"), so content is compared with
# everything but letters and digits removed; the syntax markers are looked for
# in the raw OCR text, where they are unambiguous.
WANT_WORDS = ['summary', 'probe', 'bold', 'italic', 'code',
              'quoted line', 'one thing', 'done', 'todo', 'alpha', 'beta',
              'echo', 'hello']
# Raw Markdown also means the link's URL on screen, which is the clearest
# single character sequence to look for.
WANT_SYNTAX = ['##', '**', 'https://example.test']


def words(text):
    return re.sub(r'[^a-z0-9]', '', text.lower())


class Window:
    def __init__(self, args, env, binary, label):
        self.args, self.env, self.binary, self.label = args, env, binary, label
        self.width, self.height = 1100, 800  # the app's default size

    def __enter__(self):
        self.logpath = self.args.output / (self.label + '.log')
        self.log = self.logpath.open('w')
        self.process = subprocess.Popen([str(self.binary)], env=self.env,
                                        stdout=self.log, stderr=self.log,
                                        start_new_session=True)

        def appeared():
            # xdotool search exits 1 when nothing matches yet. The app owns two
            # X windows (a hidden helper and the real one), and only the real
            # one can be captured: pick the one with an area.
            found = subprocess.run(['xdotool', 'search', '--pid', str(self.process.pid)],
                                   env=self.env, text=True, capture_output=True).stdout.split()
            best, area = None, 0
            for wid in found:
                geometry = subprocess.run(['xdotool', 'getwindowgeometry', '--shell', wid],
                                          env=self.env, text=True, capture_output=True).stdout
                w = re.search(r'WIDTH=(\d+)', geometry)
                h = re.search(r'HEIGHT=(\d+)', geometry)
                # The helper is 1x1, and the real window reports 0x0 until it is
                # mapped: both are "not yet".
                if w and h and int(w.group(1)) >= 200 and int(h.group(1)) >= 200:
                    if int(w.group(1)) * int(h.group(1)) > area:
                        best, area = wid, int(w.group(1)) * int(h.group(1))
            return best

        self.win = until(appeared, self.label + ' window to open', 30)
        # GTK remembers the last size in dconf, so a probe that shrank the
        # window last time would open at 640 points here — and under 700 the
        # sidebar is toggled away, so there would be no list to click.
        #
        # The window is then made tall enough for the whole reply: Asuka's GTK
        # host does not scroll on wheel events in this build, so a single
        # screenshot is the only reliable read of a long message. 1100x1500 on
        # a 1400x1700 screen holds all of it.
        self.resize(1100, 1500)
        return self

    def resize(self, width, height):
        run(['xdotool', 'windowsize', self.win, str(width), str(height)], env=self.env)
        time.sleep(1.5)
        return self.measure()

    def measure(self):
        """Read the window's own size: the screenshots are of the window, not
        of the 1280x900 screen it sits on."""
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', self.win], env=self.env)
        self.width = int(re.search(r'WIDTH=(\d+)', geometry).group(1))
        self.height = int(re.search(r'HEIGHT=(\d+)', geometry).group(1))
        return self.width, self.height

    def __exit__(self, *_):
        # Back to the app's default before it closes: GTK keeps the last size
        # for the app id, and the other desktop probes (desktop-hermes-smoke.py,
        # desktop-herdr.py) click at coordinates of an 1100x800 window.
        try:
            run(['xdotool', 'windowsize', self.win, '1100', '800'], env=self.env)
            time.sleep(.5)
        except subprocess.CalledProcessError:
            pass
        stop(self.process)
        self.log.close()
        self.logpath.write_text(self.logpath.read_text().replace(self.args.token, '[redacted]'))

    def capture(self, name):
        if self.process.poll() is not None:
            raise RuntimeError(self.label + ' window exited; see ' + str(self.logpath))
        image = self.args.output / (self.label + '-' + name + '.png')
        run(['import', '-window', self.win, str(image)], env=self.env)
        return image

    def words(self, image):
        raw = run(['tesseract', str(image), 'stdout', '--psm', '11', 'tsv'])
        return [w for w in csv.DictReader(io.StringIO(raw), delimiter='\t',
                                          quoting=csv.QUOTE_NONE)
                if w['text'].strip()]

    def screen(self, name):
        image = self.capture(name)
        return image, ' '.join(w['text'] for w in self.words(image))

    def transcript(self, name):
        """The transcript column, OCR'd in horizontal bands.

        One pass over the whole column loses lines (a 15px body over 1400
        points is too much for tesseract's layout analysis at once), so the
        column is cut into overlapping 260-point bands, each enlarged 250% and
        leveled, and the bands are joined. The column is (width - the 264-point
        sidebar) wide, below the 44-point header; under 700 points the sidebar
        is toggled away (views.go phoneWindow) and the column is the window.
        """
        image = self.capture(name)
        width, height = self.measure()
        left, top = (0, 44) if width <= 700 else (264, 44)
        column = self.args.output / (self.label + '-' + name + '-column.png')
        run(['convert', str(image), '-crop',
             str(width - left) + 'x' + str(height - top) + '+' + str(left) + '+' + str(top),
             '+repage', str(column)])
        text = []
        # Bands overlap by more than they step: a line cut in half by a band
        # edge is read by the next one. The step is 100 (not 150) because a row
        # that lands on a band's last few lines is dropped by tesseract's layout
        # analysis — a table row did, after U2's card insets moved the block two
        # points down (docs/M155-U2.md §3).
        step, band = 100, 260
        for y in range(0, max(height - top - band, 0) + step, step):
            part = self.args.output / (self.label + '-' + name + '-band.png')
            run(['convert', str(column), '-crop', str(width - left) + 'x' + str(band) + '+0+'
                 + str(y), '+repage', '-resize', '250%', '-colorspace', 'gray',
                 '-auto-level', str(part)])
            text.append(run(['tesseract', str(part), 'stdout', '--psm', '6']))
        return image, ' '.join(text)

    def see(self, name, phrases, timeout=60):
        def visible():
            image, text = self.screen(name)
            flat = re.sub(r'\s+', ' ', text)
            return all(p in flat for p in phrases)
        until(visible, self.label + ' window shows ' + ', '.join(phrases), timeout)
        print('ok ' + self.label + ' screenshot ' + str(self.args.output / (self.label + '-' + name + '.png')),
              flush=True)

    def click(self, x, y):
        run(['xdotool', 'mousemove', str(x), str(y), 'click', '1'], env=self.env)

    def select_newest(self, marker):
        """Open the newest session — the one this run just created.

        Its title is Hermes' own summary of the prompt, not the prompt, so the
        row is found by position (the list is newest first, and this session is
        the newest thing on the machine) and confirmed by content: the user
        message in the transcript begins with the marker.
        """
        def selected():
            self.click(130, 228)
            time.sleep(1.2)
            _, text = self.transcript('select')
            return words(marker) in words(text)

        until(selected, self.label + ' transcript shows this run\'s prompt', 90)
        print('ok ' + self.label + ' opened the session holding ' + marker, flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True, help='the build under test')
    parser.add_argument('--before', type=Path, required=True, help='the build before S1')
    parser.add_argument('--roostd', type=Path, required=True)
    parser.add_argument('--url', default='http://127.0.0.1:9119')
    parser.add_argument('--token-file', type=Path,
                        default=Path.home() / '.hermes/secrets/dashboard-session-token')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    args.before = args.before.resolve()
    args.roostd = args.roostd.resolve()
    args.output = args.output.resolve()
    url = urllib.parse.urlsplit(args.url)
    if url.username or url.password or url.query or url.fragment:
        parser.error('--url must not contain credentials, query or fragment')
    for executable in ['Xvfb', 'xdotool', 'import', 'tesseract']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    args.token = args.token_file.read_text().strip()
    if not args.token:
        parser.error('empty token file')
    args.output.mkdir(parents=True, exist_ok=False)
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def api(route):
        request = urllib.request.Request(args.url.rstrip('/') + route,
                                         headers={'Authorization': 'Bearer ' + args.token})
        with opener.open(request, timeout=15) as response:
            return json.load(response)

    rows = api('/api/sessions?limit=1')
    print('ok real Hermes REST: total=' + str(rows['total']), flush=True)
    marker = 'ROOSTMD' + str(int(time.time()))
    # The marker comes first so the session row's title is unique in the
    # sidebar: this machine's Hermes holds thousands of sessions, and several
    # of them already start with "Reply with …".
    prompt = (marker + ' reply with exactly this Markdown, nothing else:\n\n' + SAMPLE)

    # One real turn, through roostd, so the reply in the store is a model's.
    sent = subprocess.run([str(args.roostd), 'send', '--new', '--agent', 'hermes',
                           '--hermes-url', args.url, '--hermes-token', args.token,
                           '--text', prompt, '--timeout', '5m', '--json'],
                          text=True, capture_output=True, timeout=330)
    (args.output / 'send.stdout.json').write_text(sent.stdout)
    if sent.returncode != 0:
        raise RuntimeError('roostd send failed (' + str(sent.returncode) + '): '
                           + sent.stderr.replace(args.token, '[redacted]')[:600])
    # roostd reports the session it opened on stderr: "session_id: <id> (via …)".
    named = re.search(r'session_id: (\S+)', sent.stderr)
    if not named:
        raise RuntimeError('roostd send did not name a session: ' + sent.stderr[:400])
    sid = named.group(1)
    print('ok real turn in session ' + sid, flush=True)

    def reply():
        messages = api('/api/sessions/' + urllib.parse.quote(sid, safe='') + '/messages')['messages']
        for m in messages:
            if m['role'] == 'assistant' and 'Summary' in (m.get('content') or ''):
                return m['content']
        return None

    content = until(reply, 'the model to answer in Markdown', 300)
    (args.output / 'reply.md').write_text(content)
    for want in ['## Summary', '**bold**', '`code`', '```']:
        if want not in content:
            raise RuntimeError('the model did not answer with the sample; missing ' + want)
    print('ok the stored reply really is Markdown (' + str(len(content)) + ' chars)', flush=True)

    with tempfile.TemporaryDirectory(prefix='roost-md-') as scratch:
        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(XDG_CONFIG_HOME=scratch, GDK_BACKEND='x11', GDK_SCALE='1',
                   GDK_DPI_SCALE='1', ROOST_HERMES_URL=args.url,
                   ROOST_HERMES_TOKEN=args.token, ROOST_HERMES_AUTH='token')
        readfd, writefd = os.pipe()
        with (args.output / 'xvfb.log').open('w') as log:
            xvfb = subprocess.Popen(['Xvfb', '-displayfd', str(writefd), '-screen',
                                     '0', '1400x1700x24', '-nolisten', 'tcp'],
                                    pass_fds=(writefd,), stdout=log, stderr=log,
                                    start_new_session=True)
        os.close(writefd)
        try:
            with os.fdopen(readfd) as pipe:
                env['DISPLAY'] = ':' + pipe.readline().strip()
            # The marker is in the prompt, so the session row's title carries it.
            with Window(args, env, args.before, 'before') as window:
                window.see('sidebar', ['Pick a session'])
                window.select_newest(marker)
                flat = re.sub(r'\s+', ' ', window.transcript('transcript')[1])
                missing = [w for w in WANT_SYNTAX if w not in flat]
                if missing:
                    raise RuntimeError('the pre-S1 build no longer shows raw Markdown ('
                                       + ', '.join(missing) + '); nothing to compare: ' + flat[:400])
                if words('Summary') not in words(flat):
                    raise RuntimeError('the pre-S1 build did not open the session: ' + flat[:400])
                print('ok before S1 the transcript shows the syntax: '
                      + ' '.join(w for w in WANT_SYNTAX if w in flat), flush=True)

            with Window(args, env, args.binary, 'after') as window:
                window.see('sidebar', ['Pick a session'])
                window.select_newest(marker)
                image = window.capture('transcript')
                flat = re.sub(r'\s+', ' ', window.transcript('transcript')[1])
                missing = [w for w in WANT_WORDS if words(w) not in words(flat)]
                if missing:
                    raise RuntimeError('the window does not show ' + ', '.join(missing)
                                       + ': ' + flat[:600])
                leftover = [w for w in WANT_SYNTAX if w in flat]
                if leftover:
                    raise RuntimeError('the window still shows the syntax ' + ', '.join(leftover)
                                       + ': ' + flat[:600])
                print('ok after S1 the transcript shows the words, no syntax', flush=True)
                print('ok rendered screenshot ' + str(image), flush=True)
                # The narrowest window the app allows (main.go's MinWidth 640):
                # the same blocks must wrap, not overflow. The 393-point phone
                # layout is the web build's, and U3's round.
                width, height = window.resize(640, 900)
                print('ok the window is ' + str(width) + 'x' + str(height) + ' points', flush=True)
                if width > 700:
                    raise RuntimeError('the window did not shrink to the phone breakpoint: '
                                       + str(width))
                narrow = window.capture('min-width')
                _, text = window.transcript('min-width')
                flat = re.sub(r'\s+', ' ', text)
                if words('Summary') not in words(flat) or '##' in flat:
                    raise RuntimeError('the 640-point window did not render Markdown: ' + flat[:400])
                print('ok 640-point screenshot ' + str(narrow), flush=True)
                window.resize(1100, 1500)  # back for the rest of the run
        finally:
            stop(xvfb)
    print('DESKTOP_MARKDOWN_SMOKE=PASS; hermes untouched, window and Xvfb stopped', flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
