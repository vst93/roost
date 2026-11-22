#!/usr/bin/env python3
"""U15: starting a conversation from the window — the "new" form, in a real window.

The round's claim (docs/M216-U15.md) is the first move of the experience axis'
second step ("open the chat", docs/POSITIONING.md §1). Until this round the
window could only open a session that already existed: POST /api/v1/sessions has
been in the hub since M4-H1 and only the CLI used it, so on a hub with an empty
list the window was a dead end.

A unit test can hold the rules (app/newchat has seven cases for them), but not
the four things only a real window shows:

  1. the form is drawn on the list, above the rows it will add to — not behind a
     sheet and not somewhere the person has to go looking;
  2. the first message and the working directory go out as *this* channel's
     create call: the fixture's own ledger records the agent, the cwd and the
     text, so the criterion is the request, not a pixel that could be a button;
  3. the conversation the hub made is opened by the pane — the row the hub
     answered with is the one on screen, and the sidebar lists it after the
     create (the pane re-reads the list);
  4. a channel that cannot start one (`new:false`, the shape of both herdr
     runtimes) draws no fields and says why — instead of offering a form whose
     only answer is 501.

So the probe runs the *real* hub (`scripts/fakehub`: real routes, real bearer
check, real SSE, a scripted agent that really appends the new session), a real
GTK window on it, and reads the screen back with OCR.

Nothing here touches the user's machine: both processes are the fixture's, the
config is a temp XDG_CONFIG_HOME, and the fixture is loopback-only.

Usage: python3 scripts/smoke/desktop-newchat.py [--output DIR] [--control]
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
import tarfile
import tempfile
import time
import urllib.request

repo = Path(__file__).resolve().parents[2]
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')

# The two columns, in window pixels, for a 1280x1000 window: the sidebar is the
# 340-point list every desktop probe since M190 measures.
SIDEBAR = '380x1000+0+0'
DESK = '900x1000+380+0'

# The words this probe types. They are the probe's own sentences, so a match on
# screen cannot be a word the fixture put there.
FIRST = 'summarise the release notes'
WHERE = '/tmp/roost-newchat-probe'

ENV = None


def run(argv, **kwargs):
    kwargs.setdefault('check', True)
    done = subprocess.run(argv, env=kwargs.pop('env', ENV), capture_output=True,
                          text=True, timeout=kwargs.pop('timeout', 120), **kwargs)
    if done.returncode != 0 and kwargs.get('check', True):
        raise SystemExit('%s failed (%d): %s%s' % (argv[0], done.returncode,
                                                  (done.stdout or '')[-800:],
                                                  (done.stderr or '')[-1500:]))
    return done.stdout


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
        self.token = 'u15-' + str(os.getpid())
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
                request = urllib.request.Request(
                    url, headers={'Authorization': 'Bearer ' + self.token})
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
        raw = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=60)
        out = []
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text:
                continue
            out.append({'text': text,
                        # The desk crop starts 380 points into the window, so
                        # its boxes are shifted back into window coordinates.
                        'x': int(row['left']) // 3 + (0 if crop == SIDEBAR else 380),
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

    def band(self, name, top, height, invert=False, crop=SIDEBAR):
        """OCR one horizontal band of a column, as words in window pixels.

        The column pass misses text on a *filled* control: the Start button is a
        primary button (an accent fill with `onAccent` text), and a whole-column
        pass at 3x read the block as "A," (measured). A band at 4x with the
        image inverted reads it ("Start"), because the fill and the label swap
        which one is the dark shape. Both relaxations are the OCR's, not the
        criterion's: the check is still "the control says Start".
        """
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        cut = self.out / (name + '.crop.png')
        run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(
            int(crop.split('x')[0]), height, crop.split('+')[1], top), '+repage',
            '-resize', '400%', str(cut)], timeout=60)
        if invert:
            flipped = self.out / (name + '.inv.png')
            run(['convert', str(cut), '-negate', str(flipped)], timeout=60)
            cut = flipped
        raw = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=60)
        left = int(crop.split('+')[1])
        out = []
        for row in csv.DictReader(io.StringIO(raw), delimiter='\t', quoting=csv.QUOTE_NONE):
            text = (row.get('text') or '').strip()
            if not text:
                continue
            out.append({'text': text,
                        'x': int(row['left']) // 4 + left,
                        'y': int(row['top']) // 4 + top,
                        'w': max(1, int(row['width']) // 4),
                        'h': max(1, int(row['height']) // 4)})
        out.sort(key=lambda w: (w['y'], w['x']))
        (self.out / (name + '.rows.json')).write_text(json.dumps(out, indent=2))
        return out

    def filled(self, name, top=200, height=700, crop=SIDEBAR):
        """The box of the one accent-filled control in a band, and its label.

        A primary button is a fill with `onAccent` text: a column-wide OCR pass
        reads the block as "A," and a band pass around it still fails while the
        band includes the dark page on either side (measured twice this round).
        So the box is found from the *pixels* — the accent colour's own run in
        the band — and only that box is read, inverted at 4x, where the fill and
        the label swap which one is the dark shape.
        """
        wid = self.window()
        if not wid:
            self.fail(name, 'no roost window')
        path = self.out / (name + '.png')
        run(['import', '-window', wid, str(path)], timeout=30)
        from PIL import Image
        image = Image.open(path).convert('RGB')
        left = int(crop.split('+')[1])
        width = int(crop.split('x')[0])
        # The accent fill, from the theme's own palette (app/theme: the accent is
        # #0461be on the black palette). A run of it is a filled control; text
        # inside it is the palette's `onAccent`, so it is not part of the run.
        accent = (4, 97, 190)
        rows = []
        for y in range(top, min(image.size[1], top + height)):
            run_len = 0
            for x in range(left, left + width):
                r, g, b = image.getpixel((x, y))
                if abs(r - accent[0]) < 40 and abs(g - accent[1]) < 40 and abs(b - accent[2]) < 40:
                    run_len += 1
            if run_len > 20:
                rows.append(y)
        if not rows:
            return None
        y0, y1 = min(rows), max(rows)
        # The box's own horizontal extent, from the same colour on its middle row.
        xs = [x for x in range(left, left + width)
              if (lambda p: abs(p[0] - accent[0]) < 40 and abs(p[1] - accent[1]) < 40
                  and abs(p[2] - accent[2]) < 40)(image.getpixel((x, (y0 + y1) // 2)))]
        x0, x1 = (min(xs), max(xs)) if xs else (left, left + width)
        cut = self.out / (name + '.box.png')
        run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(
            x1 - x0 + 1, y1 - y0 + 1, x0, y0), '+repage', '-negate', '-resize', '400%',
            str(cut)], timeout=60)
        text = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '7'],
                   timeout=60).strip()
        (self.out / (name + '.txt')).write_text(text)
        return {'text': text, 'x': x0, 'y': y0, 'w': x1 - x0 + 1, 'h': y1 - y0 + 1}

    def click(self, x, y, then=0.6):
        run(['xdotool', 'mousemove', '--window', self.window(), str(x), str(y)])
        time.sleep(.2)
        run(['xdotool', 'click', '1'])
        time.sleep(then)


def flat(text):
    """OCR noise off a line: the ellipsis is U+2026 and reads back as three dots."""
    return re.sub(r'\s+', ' ', text.replace('\u2026', '...')).strip().lower()


def has_line(lines, needle):
    for line in lines:
        if needle.lower() in flat(line):
            return line
    return None


def norm(text):
    """Letters and digits only, lowercased.

    A field's text reads back with its punctuation mangled: this round OCR read
    `/tmp/roost-newchat-probe` as `'tmp/roost-newchat-probe` (the leading slash
    as an apostrophe) and `summarise the release notes` in a different word
    order. Both are the same fact about the field, so the criterion compares
    letters and digits and nothing else.
    """
    return re.sub(r'[^a-z0-9]', '', text.lower())


def says_words(lines, phrase):
    """A line that carries every word of `phrase`, in any order, ignoring
    punctuation — see `norm` for why both relaxations are needed."""
    want = [norm(w) for w in phrase.split() if norm(w)]
    for line in lines:
        have = norm(line)
        if all(w in have for w in want):
            return line
    return None


def word(words, text, crop_left=0, crop_right=380):
    for w in words:
        if w['text'].strip().lower() == text.lower() and crop_left <= w['x'] <= crop_right:
            return w
    return None


def heading_says(text):
    """The form's heading, read from its own strip at 4x.

    The card's title sits under the list's subtitle, where a column-wide pass at
    3x loses it (measured twice this round): the glyph in front of the words
    reads as punctuation, so the criterion is the words, from a crop of the top
    260 points of the column at 4x.
    """
    wid = probe.window()
    if not wid:
        probe.fail('the heading strip', 'no roost window')
    path = probe.out / 'heading.png'
    run(['import', '-window', wid, str(path)], timeout=30)
    cut = probe.out / 'heading.crop.png'
    run(['convert', str(path), '-crop', '400x260+0+0', '+repage', '-resize', '400%', str(cut)],
        timeout=60)
    raw = run(['tesseract', str(cut), 'stdout', '-l', 'eng', '--psm', '6'], timeout=60)
    (probe.out / 'heading.txt').write_text(raw)
    return text.lower() in flat(raw)


def grouped(words):
    """OCR words grouped into lines: the words sharing a baseline."""
    out, current, last_y = [], [], None
    for w in words:
        if last_y is not None and abs(w['y'] - last_y) > 12:
            out.append(current)
            current = []
        current.append(w)
        last_y = w['y']
    if current:
        out.append(current)
    return out


def field_box(words, phrase):
    """The box of the field whose placeholder is `phrase`, from OCR.

    A `TextField` draws its placeholder inside the box, so the label *is* the
    field and its own box is where a click goes. OCR splits the placeholder into
    words and reorders them freely ("Working directory (optio..."), so the match
    is against a *line* — the words sharing a baseline — and never against a
    word that merely appears elsewhere in the column (the form's help text says
    "the working directory is optional", which is the trap this avoids).
    """
    want = flat(phrase)
    for line in grouped(words):
        # `startswith`, not `in`: the form's own help text says "the working
        # directory is optional", and a substring match picks that paragraph
        # instead of the field (measured — the click landed on the sentence and
        # the typed path went nowhere).
        if not flat(' '.join(w['text'] for w in line)).startswith(want):
            continue
        left = min(w['x'] for w in line)
        top = min(w['y'] for w in line)
        height = max(w['h'] for w in line)
        # The field is 44 points tall (`theme.hitMin()`) and the placeholder is
        # drawn inside it: the click goes at the box's middle, not on the text.
        return {'x': left, 'y': top, 'w': 300, 'h': max(height, 20)}
    return None


def api(base, path, method='GET', body=None):
    data = None if body is None else json.dumps(body).encode()
    request = urllib.request.Request(
        base + path, data=data, method=method,
        headers={'Authorization': 'Bearer ' + probe.token,
                 'Content-Type': 'application/json'})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def fake_state(base):
    with urllib.request.urlopen(base + '/__fake/state', timeout=10) as response:
        return json.load(response)


def open_window(probe, binary, base, theme='black', tag='window'):
    (probe.out / 'config/roost/settings.json').write_text(json.dumps(
        {'hub': {'url': base, 'token': probe.token}, 'ui': {'theme': theme}}))
    os.chmod(probe.out / 'config/roost/settings.json', 0o600)
    probe.start(['dbus-run-session', '--', str(binary)], tag)
    time.sleep(6)
    probe.place()


def main():
    global probe
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path)
    parser.add_argument('--asuka', default=cli)
    parser.add_argument('--control', action='store_true',
                        help='run the same window with the create call removed and expect '
                             'the request criterion to go red (the criterion has teeth)')
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u15-'))
    out.mkdir(parents=True, exist_ok=True)
    probe = Probe(out)
    try:
        built = subprocess.run(['go', 'build', '-o', str(out / 'fakehub'), './scripts/fakehub'],
                               env=probe.env, cwd=str(repo), capture_output=True, text=True,
                               timeout=300)
        if not (out / 'fakehub').is_file():
            probe.fail('the fixture builds', 'rc=%d out=%r err=%r' % (
                built.returncode, (built.stdout or '')[-600:], (built.stderr or '')[-1200:]))
        appdir = repo / 'app'
        if args.control:
            # The control: the same tree with the create's text blanked. If the
            # probe still passes, the criteria are reading something other than
            # this round's work.
            import shutil
            control = out / 'control-app'
            if control.exists():
                shutil.rmtree(control)
            shutil.copytree(appdir, control,
                            ignore=shutil.ignore_patterns('dist', '*.tar.gz'))
            text = (control / 'newchatview.asuka').read_text()
            if 'let made = try await starter(connection, on, where, draft, 180000)' not in text:
                probe.fail('the control can be built', 'the create call is not where it was')
            # The control sends a fixed sentence instead of the draft. The press
            # and the whole path stay real — a create *does* go out — so the only
            # difference is which text it carried, and check 2 (the fixture's
            # ledger) must go red on exactly that. A control that produced no
            # request at all would only prove the button works, not that the
            # criterion reads the request.
            text = text.replace('let made = try await starter(connection, on, where, draft, 180000)',
                                'let made = try await starter(connection, on, where, "CONTROL-TEXT", 180000)')
            (control / 'newchatview.asuka').write_text(text)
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

        # ---- the hub: one channel that can start a conversation ----
        port = 8493
        base = 'http://127.0.0.1:%d' % port
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port,
                     '--token', probe.token, '--extra-sessions', '2', '--no-pending'], 'fakehub')
        agents = probe.wait_json(base + '/api/v1/agents', 'the hub answers')
        # The bit this round added, read from the hub rather than assumed: the
        # window's whole decision to draw the form comes from it.
        primary = next(a for a in agents['agents'] if a['name'] == agents['primary'])
        if primary.get('new') is not True:
            probe.fail('the hub says this channel can start a conversation',
                       'new = %r on %r' % (primary.get('new'), primary))
        if primary.get('send') is not True:
            probe.fail('the hub says this channel can start a conversation',
                       'send = %r — the fixture is not the shape this probe is about'
                       % (primary.get('send'),))
        probe.log('the hub says this channel can start a conversation',
                  'new:true, send:true on %s' % primary['name'])
        sessions = probe.wait_json(base + '/api/v1/sessions', 'the hub lists')
        before = sessions['count']

        # ---- a display of its own ----
        display = next(n for n in range(160, 260)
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

        open_window(probe, binary, base)

        # ---- 1. the form is on the list, with both fields ----
        #
        # The heading is read at 4x: the form's own title is a 15-point headline
        # on the card, and at 3x the same strip read back "(*) New conversation"
        # (the glyph in front of it as a bullet) while the *first* pass — a whole
        # column at 3x — lost it entirely. So the heading is its own strip at 4x
        # and the fields stay on the column pass, which reads their placeholders.
        words = probe.words('01-form', SIDEBAR)
        lines = probe.lines(words)
        (out / '01-form.lines.txt').write_text('\n'.join(lines))
        if not heading_says('New conversation'):
            probe.fail('the list draws a "new conversation" form',
                       'no heading on the card: %r' % (lines,))
        first = field_box(words, 'First message')
        where = field_box(words, 'Working directory')
        if first is None or where is None:
            probe.fail('the form has both fields',
                       'first=%r where=%r in %r' % (first, where, lines))
        # Above the rows: the form's heading is over the first session row, so
        # what it makes lands in the list below it.
        rows = [w for w in words if 'deploy the staging build' in flat(w['text'])]
        if rows and first['y'] > rows[0]['y']:
            probe.fail('the form is above the rows it adds to',
                       'the first field (y=%d) is below the first row (y=%d)'
                       % (first['y'], rows[0]['y']))
        probe.log('the list draws the form above its rows',
                  '"New conversation" + both fields, the first at y=%d' % first['y'])

        # ---- 2. the press goes out as this channel's create call ----
        probe.click(where['x'] + 30, where['y'] + where['h'] // 2, then=0.4)
        run(['xdotool', 'type', '--delay', '20', WHERE])
        time.sleep(.4)
        probe.click(first['x'] + 30, first['y'] + first['h'] // 2, then=0.4)
        run(['xdotool', 'type', '--delay', '20', FIRST])
        time.sleep(.6)
        words = probe.words('02-typed', SIDEBAR)
        lines = probe.lines(words)
        (out / '02-typed.lines.txt').write_text('\n'.join(lines))
        if not says_words(lines, FIRST) or not says_words(lines, WHERE):
            probe.fail('what was typed is in the fields it was typed into',
                       'first=%r where=%r in %r' % (
                           says_words(lines, FIRST), says_words(lines, WHERE), lines))
        # The Start button is a filled control: its label needs the inverted
        # band pass (`Probe.band`), because the accent fill reads as one dark
        # block in a column-wide pass.
        start = probe.filled('03-start', top=first['y'] - 10, height=140)
        if start is None or 'start' not in flat(start['text']):
            probe.fail('the form has a Start control',
                       'no filled "Start" control under the fields: %r' % (start,))
        probe.click(start['x'] + start['w'] // 2, start['y'] + start['h'] // 2, then=3.0)

        state = None
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline:
            state = fake_state(base)
            if any(c.get('kind') == 'create' for c in state['calls']):
                break
            time.sleep(.5)
        creates = [c for c in (state or {'calls': []})['calls'] if c.get('kind') == 'create']
        if len(creates) != 1:
            probe.fail('ONE PRESS STARTS ONE CONVERSATION',
                       '%d create call(s) after one press: %r' % (len(creates), state))
        call = creates[0]
        if call.get('text') != FIRST:
            probe.fail('ONE PRESS STARTS ONE CONVERSATION',
                       'the fixture was asked for %r, not %r' % (call.get('text'), FIRST))
        if call.get('cwd') != WHERE:
            probe.fail('ONE PRESS STARTS ONE CONVERSATION',
                       'cwd = %r, not %r' % (call.get('cwd'), WHERE))
        if call.get('agent') != primary['name']:
            probe.fail('ONE PRESS STARTS ONE CONVERSATION',
                       'the create went to %r, not the hub\'s primary %r'
                       % (call.get('agent'), primary['name']))
        # And nothing else was pressed: one create, no approve, no send into an
        # existing conversation.
        others = [c['kind'] for c in state['calls'] if c.get('kind') not in ('create',)]
        if others:
            probe.fail('ONE PRESS STARTS ONE CONVERSATION',
                       'the press also sent %r' % (others,))
        (out / '03-fake-state.json').write_text(json.dumps(state, indent=2))
        probe.log('ONE PRESS STARTS ONE CONVERSATION',
                  'exactly one create(%s, cwd=%s, text=%r) and nothing else'
                  % (call['agent'], call['cwd'], call['text']))

        # ---- 3. the pane opens what the hub made, and the list has the new row ----
        after = probe.wait_json(base + '/api/v1/sessions', 'the hub lists again')
        if after['count'] != before + 1:
            probe.fail('the hub has the conversation the create made',
                       '%d session(s), was %d' % (after['count'], before))
        made = next(s for s in after['sessions'] if s['id'].endswith('-new'))
        time.sleep(3)
        words = probe.words('04-opened')
        lines = probe.lines(words)
        (out / '04-opened.lines.txt').write_text('\n'.join(lines))
        # The pane is the right-hand column: it is the new conversation, named by
        # the hub's own title (the fixture titles a created session with its
        # first message).
        # The pane names the conversation with its first message (the hub's own
        # title for a created session), and it read the conversation it made:
        # the count line is the transcript's, not a placeholder. The feed's body
        # text is 13-point `text` on the card — legible to a person and below
        # what this pass resolves, which is why the *title* and the *count* are
        # the two facts read here.
        if not says_words(lines, FIRST):
            probe.fail('the conversation the hub made is the one on screen',
                       'no %r in the pane: %r' % (FIRST, lines))
        if not any(re.search(r'\b2\b.*events', flat(line)) for line in lines):
            probe.fail('the pane read the conversation it opened',
                       'no "2 events" line: %r' % (lines,))
        if has_line(lines, 'Conversation unavailable') or has_line(lines, 'Untitled session'):
            probe.fail('the pane read the conversation it opened',
                       'the pane says it could not read it: %r' % (lines,))
        side = probe.lines(probe.words('05-sidebar-after', SIDEBAR))
        (out / '05-sidebar-after.lines.txt').write_text('\n'.join(side))
        # The new row is in the list, and the form was cleared: a form that kept
        # the text would look like the create did not happen.
        if not says_words(side, FIRST):
            probe.fail('the list shows the conversation that was just made',
                       'no new row in the sidebar: %r' % (side,))
        if has_line(side, 'deploy the staging build') is None:
            probe.fail('the list still has the rows it had',
                       'the old rows are gone: %r' % (side,))
        probe.log('the pane opens what the hub made, and the list has the row',
                  'session %s in both columns, %d rows in the list' % (made['id'], after['count']))

        # ---- 4. a channel that cannot start one says so, and draws no fields ----
        #
        # `--no-new` is the shape of both herdr runtimes: send:true, new:false.
        # The hub answers 501 to a create, so a form here would be a control whose
        # only possible answer is that status.
        for proc, log in reversed(probe.procs):
            if log.name.endswith('window.log'):
                stop(proc)
                log.close()
        probe.procs = [(p, l) for p, l in probe.procs if not l.closed]
        port2 = 8494
        base2 = 'http://127.0.0.1:%d' % port2
        probe.start([str(out / 'fakehub'), '--listen', '127.0.0.1:%d' % port2,
                     '--token', probe.token, '--extra-sessions', '1', '--no-pending',
                     '--no-new'], 'fakehub-no-new')
        agents2 = probe.wait_json(base2 + '/api/v1/agents', 'the second hub answers')
        quiet = next(a for a in agents2['agents'] if a['name'] == agents2['primary'])
        if quiet.get('new') is not False:
            probe.fail('a channel that cannot start one says new:false',
                       'new = %r' % (quiet.get('new'),))
        if quiet.get('send') is not True:
            probe.fail('a channel that cannot start one still sends',
                       'send = %r — this is not the herdr shape' % (quiet.get('send'),))
        # The hub's own refusal, before the window is asked to draw anything: a
        # create on this channel is a 501, not a 502 with an adapter's sentence.
        try:
            api(base2, '/api/v1/sessions', 'POST', {'text': 'never'})
            probe.fail('the hub refuses a create on this channel with 501',
                       'the create was accepted')
        except urllib.error.HTTPError as err:
            if err.code != 501:
                probe.fail('the hub refuses a create on this channel with 501',
                           'status %d' % err.code)
            said = err.read().decode()
            if 'cannot start a new session' not in said:
                probe.fail('the hub refuses a create on this channel with 501',
                           'the sentence does not say why: %r' % said)
        probe.log('the hub refuses a create on this channel with 501',
                  'new:false, send:true, 501 "cannot start a new session"')

        open_window(probe, binary, base2, tag='window-no-new')
        words = probe.words('06-no-new', SIDEBAR)
        lines = probe.lines(words)
        (out / '06-no-new.lines.txt').write_text('\n'.join(lines))
        # The sentence, as words: a 12-point line in a 340-point column wraps,
        # and OCR reorders the two lines freely (measured: "This it channel
        # cannot start conversation; a reply in already exists..."), so the
        # criterion is every word of the sentence, in any order.
        if not says_words(lines, 'this channel cannot start a conversation'):
            probe.fail('A CHANNEL THAT CANNOT START ONE SAYS SO',
                       'no sentence about it: %r' % (lines,))
        if field_box(words, 'First message') is not None:
            probe.fail('A CHANNEL THAT CANNOT START ONE SAYS SO',
                       'the form still draws a first-message field: %r' % (lines,))
        # The same inverted band, over the whole column this time: a filled
        # button anywhere in it would be found, and this hub must have none.
        if probe.filled('07-no-new-band', top=200, height=700) is not None:
            probe.fail('A CHANNEL THAT CANNOT START ONE SAYS SO',
                       'the form still draws a Start control: %r' % (lines,))
        if not has_line(lines, 'deploy the staging build'):
            probe.fail('A CHANNEL THAT CANNOT START ONE SAYS SO',
                       'the list itself is missing, so this proves nothing: %r' % (lines,))
        probe.log('A CHANNEL THAT CANNOT START ONE SAYS SO',
                  'the sentence and no fields, with the list still drawn')

        print('screenshots in ' + str(out), flush=True)
        print('U15=PASS %d checks' % len(probe.results), flush=True)
    except SystemExit:
        raise
    except Exception as exc:  # noqa: BLE001 — a probe that dies must say why
        probe.fail('the probe ran', '%s: %s' % (type(exc).__name__, exc))
    finally:
        for proc, log in reversed(probe.procs):
            stop(proc)
            if not log.closed:
                log.close()
        print('LEFT_OVER_PROCESSES=%d' % len(probe.procs), flush=True)
        print('DONE', flush=True)


if __name__ == '__main__':
    main()
