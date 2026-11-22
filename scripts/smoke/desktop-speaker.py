#!/usr/bin/env python3
"""U20: the conversation is a chat, not a protocol log — read off the glass.

The round's claim (docs/M221-U20.md) is the second item of the experience axis
(docs/POSITIONING.md §1): "transcripts, not scrollback". Markdown, the live
reply, tool folding and the in-conversation find all landed; what stayed on the
glass was the hub's own vocabulary — every row opened with `user · user_message`,
which is `internal/proto`'s EventType read aloud.

What only a real window can say is what a person actually reads, so this probe
starts the *real* hub (`scripts/fakehub`: real routes, real bearer check, real
SSE, a scripted agent), opens its conversation in a real GTK window on a real
Xvfb display, and reads the right-hand column back with OCR:

  1. the window builds from this working tree's `app/`;
  2. the hub answers the conversation this probe is about (the criteria below
     compare the screen with the hub's own answer, not with a copy in here);
  3. the conversation opens as a feed;
  4. each row names its speaker in a chat's word — "You" for the person's
     message, "Agent" for the reply, "returned" for the tool's output;
  5. no protocol word is on the glass: `user_message`, `assistant_text`,
     `tool_call`, `tool_result` are all absent from the column that draws the
     conversation;
  6. the tool row still folds: pressing its name shows the body, so the new
     vocabulary did not take the affordance with it;
  7. the same words are readable on the white theme, with the protocol words
     still absent;
  8. `--control` rebuilds a copy of `app/` with `speakerLabel` replaced by the
     old `eventMeta` line and expects criterion 5 to go red — the criteria read
     this round's work and not the fixture's.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture is loopback-only.

Usage: python3 scripts/smoke/desktop-speaker.py [--output DIR] [--control]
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
import tarfile
import tempfile
import time
import urllib.request

repo = Path(__file__).resolve().parents[2]
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')

# ENV is the probe's own environment, set once the display exists: every
# xdotool and import call has to look at the same X server the window is on.
ENV = None

# The right-hand column, in window pixels, for a 1280x1000 window: the sidebar
# is the 368-point pane every desktop probe since M190 measures, and the desk is
# what is left of it.
SIDEBAR = '380x1000+0+0'
DESK = '900x1000+380+0'

# The protocol's own words (internal/proto's EventType). None of these is a word
# a person says, and every one of them used to be printed on every row.
PROTOCOL = ['user_message', 'assistant_text', 'tool_call', 'tool_result']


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
        self.token = 'u20-' + str(os.getpid())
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

    def band(self, name, y0, y1, scale=200):
        """OCR of one horizontal band of the desk column, in window pixels.

        The whole-column read is a 300% resize of 1000 points, and at that size a
        dense monospace block's digits are dropped while a 200% read of the same
        band has them (measured twice in a row: the tool body read fine on its
        own crop and was absent from the column's read). A criterion about "this
        block is on the glass" reads the band the block is in.
        """
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        cut = self.out / (name + '.crop.png')
        run(['convert', str(path), '-crop', '900x%d+380+%d' % (max(1, y1 - y0), y0),
             '+repage', '-resize', '%d%%' % scale, str(cut)], timeout=60)
        raw = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6'], timeout=60)
        lines = [l.strip() for l in raw.splitlines() if l.strip()]
        (self.out / (name + '.lines.txt')).write_text('\n'.join(lines))
        return lines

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


def free_port():
    """A loopback port nothing is listening on.

    A fixed port is a probe that fails on a machine where that port is busy
    (measured: 8491 was taken by a `roostd serve` from another session, and the
    fixture died with `address already in use` while the probe waited for an
    answer that could never come). The fixture is loopback-only, so the port it
    gets is the probe's own business.
    """
    import socket
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def flat(text):
    """OCR noise off a line: the ellipsis is U+2026 and reads back as three dots."""
    return re.sub(r'\s+', ' ', text.replace('\u2026', '...')).strip().lower()


def has_line(lines, needle):
    for line in lines:
        if needle.lower() in flat(line):
            return line
    return None


def word_at(words, word, below=None):
    """The first whole word matching `word`, case-insensitively, with its box.

    Word boxes rather than whole lines: OCR splits one row into several lines
    (`View v source You` above the body it belongs to, `returned` alone under the
    tool's name), so a criterion written against a line would be measuring how
    tesseract happened to break the row rather than what the row says.

    `below` is a y coordinate the word has to be under. It exists because the
    window's chrome shares words with the feed: the approval panel above it says
    "this agent is not blocked", so a bare search for "Agent" finds the panel
    (measured: it did, at y=338, above the message at y=517).
    """
    for w in words:
        if re.sub(r'[^a-z]', '', w['text'].lower()) != word.lower():
            continue
        if below is not None and w['y'] <= below:
            continue
        return w
    return None


def feed_top(words):
    """The y of the feed's own count line — where the conversation starts.

    Every desktop probe since M215 locates the feed from this line rather than
    from a hardcoded coordinate: it is the one line that says how much of the
    conversation is on the glass, and the rows are below it.
    """
    for w in words:
        if not re.fullmatch(r'\d+', w['text']):
            continue
        near = [o for o in words if abs(o['y'] - w['y']) <= 12 and 'event' in o['text'].lower()]
        if near:
            return w['y']
    return None


def has_words(lines, text):
    """Every word of `text` is on the column, in any order.

    OCR re-orders a wrapped line (measured: "deploy the staging build" reads back
    as "staging build deploy the"), so a phrase match would be measuring the
    wrap rather than the row. Order is checked where it carries the claim — the
    speaker labels' positions — and nowhere else.
    """
    column = ' '.join(flat(line) for line in lines)
    for token in re.findall(r'[A-Za-z0-9][A-Za-z0-9\'-]*', text):
        if token.lower() not in column:
            return False
    return True


def protocol_words(lines):
    """The protocol vocabulary this column still prints — the criterion's subject."""
    found = []
    for word in PROTOCOL:
        hit = has_line(lines, word)
        if hit:
            found.append(hit)
    return found


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=cli)
    parser.add_argument('--control', action='store_true',
                        help='put the old eventMeta line back in a copy of app/ and expect '
                             'the "no protocol word" criterion to go red')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u20-'))
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    try:
        run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'], cwd=str(repo))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with the row's speaker label drawn the
            # way it was before this round. If the probe still passes, the
            # criteria are reading something other than this round's work.
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control, ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'transcript.asuka').read_text()
            before = 'Text(speakerLabel(e.type)) { color: theme.palette.text2; font: Font(size: 12) }'
            after = 'Text(tr.eventMeta(role: e.role, type: e.type)) { color: theme.palette.text2; font: Font(size: 12) }'
            if before not in text:
                probe.fail('the control can be built', 'the speaker label is not where it was')
            text = text.replace(before, after)
            second = 'Text(speakerLabel(e.type)) { grow: 1; font: .headline; color: theme.palette.text }'
            second_after = 'Text(tr.eventMeta(role: e.role, type: e.type)) { grow: 1; font: .headline; color: theme.palette.text }'
            if second not in text:
                probe.fail('the control can be built', 'the prose speaker label is not where it was')
            (control / 'transcript.asuka').write_text(text.replace(second, second_after))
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

        # ---- one hub, one conversation of three events ----
        #
        # `--no-pending`: the approval panel above the feed is the other rounds'
        # subject, and it is tall enough to push the feed below the fold. This
        # probe is about the rows' own words.
        port = free_port()
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2', '--no-pending'], 'fakehub')
        agents = probe.wait_json('http://127.0.0.1:%d/api/v1/agents' % port, 'the hub answers')
        sessions = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions' % port, 'the hub lists')
        name = agents['primary'] or agents['agents'][0]['name']
        sid = next(s['id'] for s in sessions['sessions'] if s['agent'] == name)
        page = probe.wait_json('http://127.0.0.1:%d/api/v1/sessions/%s/transcript'
                               % (port, sid), 'the hub answers a transcript')
        events = page['events']
        types = [e['type'] for e in events]
        # The criteria below compare the screen with this answer: three rows, one
        # of each kind the round is about.
        for want in ('user_message', 'assistant_text', 'tool_result'):
            if want not in types:
                probe.fail('the hub answers the conversation this probe is about',
                           'no %s among %r' % (want, types))
        probe.log('the hub answers the conversation',
                  '%d events: %s' % (len(events), ', '.join(types)))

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
        title = next(s['title'] for s in sessions['sessions'] if s['id'] == sid)
        if not has_words(lines, title):
            probe.fail('the list has the conversation to open', 'no %r in %r' % (title, lines))
        title_word = next(w for w in words if w['text'].lower().startswith(title.lower().split()[0]))
        probe.click(title_word['x'] + title_word['w'] // 2, title_word['y'] + title_word['h'] // 2)
        time.sleep(2.5)

        words = probe.words('02-open')
        lines = probe.lines(words)
        (out / '02-open.lines.txt').write_text('\n'.join(lines))
        # The person's own message is the row that proves the feed is open: it is
        # the first event, and its text is the session's title (the fixture's
        # shape). The reply's body is "waiting on you", which the approval panel's
        # own "Waiting for you" would make ambiguous — so the feed criterion uses
        # the message, and the reply is read through its speaker label below.
        said = next(e['text'] for e in events if e['type'] == 'user_message')
        if not has_words(lines, said):
            probe.fail('the conversation opens as a feed', 'no %r in %r' % (said, lines))
        probe.log('the conversation opens as a feed', 'the message %r is on screen' % said)

        # ---- 2. no protocol word is on the glass ----
        #
        # This is the round: `user_message` and friends are internal/proto's
        # EventType, and every one of them used to open a row.
        leaked = protocol_words(lines)
        if leaked:
            probe.fail('no protocol word is drawn on a row',
                       'still on the glass: %r' % (leaked,))
        probe.log('no protocol word is drawn on a row',
                  'none of %s appears in the conversation column' % ', '.join(PROTOCOL))

        # ---- 3. each row names its speaker in a chat's word ----
        #
        # The label opens its own row, so the criterion is "a line that starts
        # with this word" rather than "this word is somewhere on the column":
        # the reply's own body is the fixture's "waiting on you", which would
        # make a bare "you" search unfalsifiable.
        top = feed_top(words)
        if top is None:
            probe.fail('the feed says how much of the conversation it holds',
                       'no count line on the column: %r' % (lines,))
        you = word_at(words, 'You', below=top)
        agent = word_at(words, 'Agent', below=top)
        returned = word_at(words, 'returned', below=top)
        if you is None:
            probe.fail('the person\'s row says it is the person\'s',
                       'no "You" on the column: %r' % (lines,))
        if agent is None:
            probe.fail('the reply\'s row says it is the agent\'s',
                       'no "Agent" on the column: %r' % (lines,))
        if returned is None:
            probe.fail('the tool\'s row says what came back',
                       'no "returned" on the column: %r' % (lines,))
        # Order is part of the claim: the label belongs to the row under it, so
        # the person's label is above the message it names and the agent's is
        # below that message. Two labels in the wrong places would still be "on
        # screen" and would still be wrong.
        #
        # The message's words appear twice on this column — once as the
        # conversation's title in the header, once as the row's own body — so the
        # anchor is the *first* occurrence below the person's label. Taking the
        # first anywhere would measure the header (measured: it did).
        token = said.lower().split()[0]
        below = [w for w in words
                 if w['text'].lower().startswith(token) and w['y'] > you['y']]
        if not below:
            probe.fail('the message row is under the person\'s label',
                       'no %r below You@%d: %r' % (token, you['y'], lines))
        said_word = min(below, key=lambda w: w['y'])
        if not (you['y'] < said_word['y'] < agent['y']):
            probe.fail('each label sits above the row it names',
                       'You@%d, the message@%d, Agent@%d'
                       % (you['y'], said_word['y'], agent['y']))
        if returned['y'] < agent['y']:
            probe.fail('the tool\'s row comes after the reply it followed',
                       'returned@%d is above Agent@%d' % (returned['y'], agent['y']))
        probe.log('each row names its speaker in a chat\'s word',
                  '"You"@%d above the message@%d, "Agent"@%d, "returned"@%d'
                  % (you['y'], said_word['y'], agent['y'], returned['y']))

        # ---- 4. the tool row still folds: the vocabulary did not take the affordance ----
        tool = next(e for e in events if e['type'] == 'tool_result')
        fold = next((w for w in words if w['text'].lower().startswith(tool['tool_name'])), None)
        if fold is None:
            probe.fail('the tool row is still foldable', 'no %r on the column' % tool['tool_name'])
        probe.click(fold['x'] + fold['w'] // 2, fold['y'] + fold['h'] // 2)
        time.sleep(2.0)
        # The body is a tall block under the row, and the feed keeps its own
        # scroll position — so the block lands below the fold and a screen read
        # without scrolling would call the press "did nothing" (measured: the
        # chevron turned, the digits were off screen). The wheel is the same
        # gesture a person uses, and it is applied in small steps until the
        # block is in view: a fixed number of notches lands in a different place
        # on a 200-line body than on a two-line one (measured: 12 notches put the
        # block on the glass once and past it the next run).
        #
        # The read is a series of 220-point bands rather than one tall crop: a
        # tall crop of a dense monospace block loses the digits (measured: the
        # same screen reads "0123456789" from a 200-point band and reads nothing
        # from a 570-point one). Bands also make "somewhere in the feed" a
        # statement the probe can check without knowing where the block landed.
        run(['xdotool', 'mousemove', '--window', probe.window(), '640', '700'], check=False)

        def body_bands(tag):
            out = []
            for y in range(430, 1000, 180):
                out.extend(probe.band('%s-%d' % (tag, y), y, min(1000, y + 220)))
            return out

        band, steps = [], 0
        while steps < 8:
            band = body_bands('03-expanded')
            if any('0123456789' in b for b in band):
                break
            for _ in range(2):
                run(['xdotool', 'click', '5'], check=False)
                time.sleep(.1)
            time.sleep(.9)
            steps += 1
        if not any('0123456789' in b for b in band):
            probe.fail('pressing the tool row shows its body',
                       'no body digits in the feed after %d scroll steps: %r'
                       % (steps, band[:8]))
        # …and the row's own name is still there, so the body did not replace it.
        if not any(tool['tool_name'] in b.lower() for b in band):
            probe.fail('pressing the tool row keeps its name on the row',
                       'no %r in the feed: %r' % (tool['tool_name'], band[:8]))
        probe.log('pressing the tool row still shows its body',
                  'the body is on the glass after %d scroll step(s)' % steps)

        # ---- 5. the same words on the white theme ----
        #
        # A speaker label drawn in a color that only works on the black palette
        # would be present in the tree and absent on the page, so the window is
        # restarted on white and read again.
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
        words = probe.words('04-white-list', SIDEBAR)
        lines = probe.lines(words)
        (out / '04-white-list.lines.txt').write_text('\n'.join(lines))
        # The same "every word, in any order" rule as above: the title wraps.
        if not has_words(lines, title):
            probe.fail('the white window lists the same conversation', 'no %r in %r' % (title, lines))
        probe.click(*(lambda w: (w['x'] + w['w'] // 2, w['y'] + w['h'] // 2))(
            next(w for w in words if w['text'].lower().startswith(title.lower().split()[0]))))
        time.sleep(2.5)
        words = probe.words('05-white-open')
        lines = probe.lines(words)
        (out / '05-white-open.lines.txt').write_text('\n'.join(lines))
        white = protocol_words(lines)
        if white:
            probe.fail('the white theme draws no protocol word either', '%r' % (white,))
        wtop = feed_top(words)
        if wtop is None or word_at(words, 'You', below=wtop) is None \
                or word_at(words, 'Agent', below=wtop) is None:
            probe.fail('the speakers are readable on the white theme',
                       'no "You"/"Agent" word on the white column: %r' % (lines,))
        probe.log('the speakers are readable on the white theme, with no protocol word',
                  '"You" and "Agent" open their rows on the white palette')
    except SystemExit:
        raise
    except Exception as exc:  # noqa: BLE001 — a probe that dies must say why
        probe.fail('the probe ran', '%s: %s' % (type(exc).__name__, exc))
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            log.close()
        print('SPEAKER_LEFTOVER_PROCESSES=%d' % len(probe.procs), flush=True)
        # A probe that died must not print the round's verdict: the summary is
        # derived from the results, not from reaching the end of the function
        # (a `finally` runs on the way out of a failure too).
        red = [r for r in probe.results if r.endswith('(FAIL)')]
        if red:
            print('U20=FAIL %d of %d checks' % (len(red), len(probe.results) + 0), flush=True)
        else:
            print('U20=PASS %d checks' % len(probe.results), flush=True)


if __name__ == '__main__':
    main()
