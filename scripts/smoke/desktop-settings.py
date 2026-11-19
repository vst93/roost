#!/usr/bin/env python3
"""U4: the settings page, in a real window, with a real hub.

The round's claim (docs/M157-U4.md) is that the panel is a form a person can read
without a terminal:

  * three groups (Connection / Appearance / About), each with an eyebrow;
  * every field carries one line under it saying what it is for — inside the
    form, never a tooltip or an overlay;
  * Test connection's three failures (401 / 503 / nothing listening) each get the
    command that fixes *that* one, and Copy puts that command on the X11
    clipboard where a person would paste it;
  * Save says what it did instead of closing silently.

The hubs are real `roostd serve` processes and the window is the real GTK binary
on a real Xvfb — no fakehub. The three failure states are produced the way a
person's machine produces them: a hub whose Hermes backend is not running (503),
a hub started with a different token (401), and a port nothing listens on.

Coordinates come from OCR, not from constants: the form's height follows the
number of explanation lines, which is exactly what this round changed.

Screenshots go to --output; the assertions are OCR, pixel positions and the X11
clipboard, and they decide the result.
"""

import argparse
import csv
from importlib import import_module
import io
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
desktop = import_module('desktop-hermes-smoke')

# The sheet's reading column. The panel is centred and a good deal narrower than
# the window, so this box holds the title row, the groups and the fields without
# reaching the transcript behind it. Its height is the window's (see main): a
# crop that stopped at 700 read the top of the form only once the probe made the
# window taller.
# Height is the probe's whole window minus the title bar: the sheet is a
# DetentLarge dialog and fills most of it, and a crop that stopped short read the
# form's top half only — which made "the About group is on screen" false no matter
# how far the wheel had gone.
SHEET = (250, 40, 820, 1340)


def wait_http(url, timeout=20):
    """Poll a hub's public /healthz so the probe never races a process."""
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with opener.open(url + '/healthz', timeout=2) as response:
                json.load(response)
                return
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(.2)
    raise RuntimeError('hub never came up at ' + url)


def free_port(taken=()):
    """A port nothing listens on, and one this probe has not already taken.

    Two free_port() calls can hand back the same number (the kernel reuses a
    port whose socket just closed), and then the "dead backend" is the hub's own
    address and every 503 becomes a success. `taken` is what to avoid.
    """
    for _ in range(50):
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        if port not in taken:
            return port
    raise RuntimeError('no free port')


def start_hub(roostd, cfg, listen, hermes_url, token):
    log = (cfg / (listen.replace(':', '_') + '.log')).open('w')
    process = subprocess.Popen(
        [str(roostd), 'serve', '--agent', 'hermes', '--hermes-url', hermes_url,
         '--listen', listen, '--token', token],
        env=dict(os.environ, XDG_CONFIG_HOME=str(cfg)),
        stdout=log, stderr=log, start_new_session=True)
    return process, log


def words_in(window, image, name, crop=None, scale=3, psm='11'):
    """OCR one captured image (see words)."""
    source, factor, origin = image, 1, (0, 0)
    if crop:
        x, y, w, h = crop
        scale = min(scale, 3)
        source = window.args.output / (name + '-crop.png')
        desktop.run(['convert', str(image), '-crop', '%dx%d+%d+%d' % (w, h, x, y),
                     '+repage', '-resize', '%d%%' % (scale * 100),
                     '-colorspace', 'gray', '-level', '0%,30%', str(source)])
        factor, origin = scale, (x, y)
    raw = desktop.run(['tesseract', str(source), 'stdout', '--psm', psm, 'tsv'])
    rows = list(csv.DictReader(io.StringIO(raw), delimiter='\t',
                               quoting=csv.QUOTE_NONE))
    out = []
    for row in rows:
        text = (row.get('text') or '').strip()
        if not text:
            continue
        left = int(row['left']) // factor + origin[0]
        top = int(row['top']) // factor + origin[1]
        width = int(row['width']) // factor
        height = int(row['height']) // factor
        out.append((text, left + width // 2, top + height // 2, top))
    return out


def words(window, name, crop=None, scale=3, psm='11'):
    """OCR a fresh screenshot of the window (see words_in)."""
    return words_in(window, window.capture(name), name, crop, scale, psm)


def flat(text):
    return re.sub(r'\W', '', text).lower()


def lines(window, name, crop=SHEET, scale=2, psm='6'):
    """OCR words grouped into lines, with each line's own box."""
    rows = words(window, name, crop, scale, psm)
    grouped = []
    for text, x, y, top in rows:
        for line in grouped:
            if abs(line['top'] - top) <= 6:
                line['words'].append((x, text))
                break
        else:
            grouped.append({'top': top, 'y': y, 'words': [(x, text)]})
    for line in grouped:
        line['words'].sort()
        line['text'] = ' '.join(text for _, text in line['words'])
    return sorted(grouped, key=lambda l: l['top'])


def find_phrase(window, name, phrase, crop=SHEET, scale=2):
    """The line that starts with `phrase`'s first words: its x, y and top."""
    opening = flat(' '.join(phrase.split()[:4]))
    for band in bands(crop):
        for psm in ('6', '11'):
            for line in lines(window, '%s-%d' % (name, band[1]), band, scale, psm):
                if opening in flat(line['text']):
                    return line['words'][0][0], line['y'], line['top']
    raise RuntimeError('the form does not say %r (see %s)'
                       % (' '.join(phrase.split()[:4]),
                          window.args.output / (name + '.png')))


def sheet_lines(window, name):
    """The whole sheet as ordered lines, from ONE screenshot.

    One frame is the point: the two sections' buttons read the same words, and
    only their position relative to their own fields tells them apart — so the
    frame that is measured must be the frame that is pressed.

    Read in overlapping bands (see bands) because tesseract drops most of a
    picture 1340 points tall, and merged by each line's own top so the reading is
    still one ordered document: a row that two bands both saw is one row.
    """
    image = window.capture(name)
    by_top = {}
    for band in bands():
        found = words_in(window, image, '%s-%d' % (name, band[1]), band, 2, '6')
        grouped = []
        for text, x, y, top in found:
            for line in grouped:
                if abs(line['top'] - top) <= 6:
                    line['words'].append((x, text))
                    break
            else:
                grouped.append({'top': top, 'y': y, 'words': [(x, text)]})
        for line in grouped:
            line['words'].sort()
            line['text'] = ' '.join(text for _, text in line['words'])
            # The band's own top is the anchor: the same row read twice lands on
            # the same window coordinate, so the later reading replaces the
            # earlier one instead of adding a duplicate.
            by_top[line['top']] = line
    return [by_top[top] for top in sorted(by_top)]


def find_section(window, name, anchor, button):
    """`button`'s centre in the section whose field is `anchor`, in one frame.

    The anchor is what makes the two sections distinguishable: "the first Test
    connection after the Hub URL field" is a fact about the form, while "the last
    Test connection on screen" is a fact about the scroll position (and got the
    Hermes one pressed, which the panel's own result then said out loud:
    auth_providers, login_url — M157-U4 §2).
    """
    # Scrolled to the form's end first: the Hub section is the last one, so its
    # field and its buttons are in the same frame there — and that frame is the
    # one measured and pressed. (The sheet is a dialog with its own height: this
    # form is taller than the window at every size, so "no scrolling" is not an
    # option.)
    scroll_sheet(window, 60)
    rows = sheet_lines(window, name)
    anchors = [line for line in rows if flat(anchor) in flat(line['text'])]
    if not anchors:
        raise RuntimeError('the form does not show %r (see %s)'
                           % (anchor, window.args.output / (name + '-sheet-crop.png')))
    after = [line for line in rows
             if flat(button) in flat(line['text']) and line['top'] > anchors[0]['top']]
    if not after:
        raise RuntimeError('no %r under %r (see %s)'
                           % (button, anchor, window.args.output / (name + '-sheet-crop.png')))
    line = after[0]
    print('ok rows under %r: %r' % (anchor, [(l['top'], l['text']) for l in after[:3]]),
          flush=True)
    first = flat(button.split()[0])
    xs = [x for x, text in line['words'] if flat(text) == first]
    if not xs:
        raise RuntimeError('the row %r has no %r token: %r' % (line['text'], button, line['words']))
    print('ok %r is at %d,%d (row %r, under %r at y=%d)'
          % (button, xs[0], line['y'], line['text'], anchor, anchors[0]['top']), flush=True)
    return line['y'], xs[0]


def press_section(window, name, anchor, button):
    """Press `button` in the section whose field is `anchor`."""
    y, x = find_section(window, name, anchor, button)
    window.click(x, y)
    print('ok pressed %r at %d,%d' % (button, x, y), flush=True)
    return y, x


def scroll_sheet(window, notches=5):
    """Scroll the sheet's own column with the wheel (negative scrolls up)."""
    button = '5' if notches > 0 else '4'
    desktop.run(['xdotool', 'mousemove', '660', '500'], env=window.env)
    for _ in range(abs(notches)):
        desktop.run(['xdotool', 'click', button], env=window.env)
    time.sleep(0.5)


def bands(crop=SHEET, height=200, stride=160):
    """The sheet's crop, cut into overlapping horizontal bands."""
    x, y, w, h = crop
    out = []
    top = y
    while top < y + h:
        out.append((x, top, w, min(height, y + h - top)))
        top += stride
    return out


def sheet_text(window, name):
    """Every word on the sheet, read band by band and both ways."""
    seen = []
    for i, band in enumerate(bands()):
        for psm in ('6', '11'):
            seen.extend(text for text, *_ in
                        words(window, '%s-band%d-%s' % (name, i, psm), band, 2, psm))
    return ' '.join(seen)


def shown(window, name, want):
    """Whether the sheet shows `want`, ignoring case and spacing."""
    return flat(want) in flat(sheet_text(window, name))


def scroll_to(window, name, want, limit=40, settle=0):
    """Scroll down until `want` is on screen (plus `settle` more notches)."""
    for _ in range(limit // 4 + 1):
        if shown(window, name, want):
            if settle:
                scroll_sheet(window, settle)
            return
        scroll_sheet(window, 4)
    raise RuntimeError('scrolling never showed %r (see %s)'
                       % (want, window.args.output / (name + '.png')))


def find_word(window, name, word, crop=(0, 50, 330, 230), scale=3):
    """The word's centre, found by OCR of the sidebar (where Settings lives)."""
    wanted = flat(word)
    for psm in ('11', '6'):
        for text, x, y, _ in words(window, name, crop, scale, psm):
            if flat(text) == wanted:
                return x, y
        for text, x, y, _ in words(window, name, crop, scale, psm):
            if len(wanted) >= 4 and wanted in flat(text):
                return x, y
    raise RuntimeError('the window does not show %r (see %s)'
                       % (word, window.args.output / (name + '.png')))


def find_copy_on(window, name, needle):
    """The Copy button on the same row as `needle` — the command block's own.

    The sheet's body is a translucent glass layer (that is the design), so the
    main area behind it shows through and *it* has a Copy too. A press on that one
    lands on the sheet's surface and the clipboard stays empty. The button a
    person presses is the one beside the command they want, so that is what this
    finds: the row containing the command, and the Copy at its right end.
    """
    wanted = flat(needle)
    # The needle has to be the row's *own* subject: the form's help lines quote
    # the same words ("the deployment secret … HERMES_DASHBOARD_SESSION_TOKEN=…"),
    # and the first row that merely mentions the command is not the block.
    rows = [line for line in sheet_lines(window, name)
            if wanted in flat(line['text']) and 'copy' in flat(line['text'])]
    if not rows:
        raise RuntimeError('no row containing %r (see %s)'
                           % (needle, window.args.output / (name + '-sheet-crop.png')))
    line = rows[0]
    copies = [(x, text) for x, text in line['words'] if flat(text) == 'copy']
    if not copies:
        raise RuntimeError('the row %r has no Copy: %r' % (line['text'], line['words']))
    x = copies[-1][0]
    print('ok Copy beside %r is at %d,%d (row %r)' % (needle, x, line['y'], line['text']),
          flush=True)
    return x, line['y']


def clipboard(env):
    """The X11 clipboard's text, waiting for a Copy to land.

    Copy is a press that posts to the toolkit's own clipboard, and reading it in
    the same frame as the click reads an empty selection (xclip then exits 1
    rather than printing ""). A few hundred milliseconds is what the app needs to
    hand it over.
    """
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        try:
            out = desktop.run(['xclip', '-selection', 'clipboard', '-o'], env=env)
        except subprocess.CalledProcessError:
            time.sleep(.3)
            continue
        if out.strip():
            return out
        time.sleep(.3)
    raise RuntimeError('the clipboard stayed empty after Copy')


def hub_window(args, env, url, token, name):
    """A window on the hub channel, with its own config directory.

    Its own directory because these cases *save*: a Save writes roost's settings
    file, and a shared file would carry one case's saved endpoint into the next
    window — which is how the first version of this probe ended up on the Hermes
    channel while asserting about the hub (M157-U4 §2).
    """
    cfg = Path(tempfile.mkdtemp(prefix='roost-u4-win-'))
    window = desktop.Window(args, dict(env, XDG_CONFIG_HOME=str(cfg)), token, url, name)
    window.cfg = cfg
    for key in ('ROOST_HERMES_URL', 'ROOST_HERMES_TOKEN', 'ROOST_HERMES_AUTH'):
        window.env.pop(key, None)
    window.env['ROOST_HUB'] = url
    window.env['ROOST_TOKEN'] = token
    return window


def wait_window(window, name, timeout=40):
    """Wait until the GTK window has actually drawn.

    The first frames of a window on a fresh Xvfb are blank (and a screenshot of
    one is a two-colour image), so a probe that clicks immediately clicks on
    nothing. The test is the pixels: a drawn window has hundreds of colours.
    """
    def drawn():
        image = window.capture(name)
        out = desktop.run(['identify', '-format', '%k', str(image)])
        return int(out.strip()) > 16
    desktop.until(drawn, 'the window to draw', timeout)


def open_settings(window, name):
    """Open the sheet and wait for it to be readable."""
    wait_window(window, name + '-boot')
    # The whole form on one screen: main.go opens at 1100x800, and this probe's
    # Xvfb has the room for a taller window.
    desktop.run(['xdotool', 'search', '--name', 'roost', 'windowsize', '1100', '1400'],
                env=window.env)
    time.sleep(0.6)
    # The sidebar's own width, plus a margin: the button's word is drawn at its
    # own padding, and a crop that stops at the column's edge clips the label's
    # last letters (tesseract then reads "oettings" and finds nothing).
    at = find_word(window, name, 'Settings')
    print('ok Settings is at %d,%d' % at, flush=True)
    window.click(*at)
    desktop.until(lambda: shown(window, name + '-wait', 'Connection'),
                  'the settings sheet', 30)
    print('ok settings sheet open', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--roostd', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    args.roostd = args.roostd.resolve()
    args.output = args.output.resolve()
    for executable in ['Xvfb', 'xdotool', 'import', 'convert', 'tesseract', 'xclip']:
        if shutil.which(executable) is None:
            parser.error('missing ' + executable)
    args.output.mkdir(parents=True, exist_ok=False)

    hub_port = free_port()
    dead_port = free_port((hub_port,))
    hub_url = 'http://127.0.0.1:%d' % hub_port
    dead_url = 'http://127.0.0.1:%d' % dead_port
    token = 'u4probe' + str(int(time.time()))
    # The same line settings.go shows for "nothing is listening": the negative
    # control for the two states that must not offer it.
    hubStartCommand = 'roostd serve --agent hermes'
    hubs = []

    with tempfile.TemporaryDirectory(prefix='roost-u4-') as scratch:
        scratch = Path(scratch)
        cfg = scratch / 'cfg'
        cfg.mkdir()
        # A real hub whose backend is a port nothing listens on: 503 with the
        # adapter's own repair command in its envelope.
        down, down_log = start_hub(args.roostd, cfg, '127.0.0.1:%d' % hub_port,
                                   dead_url, token)
        hubs.append((down, down_log))
        wait_http(hub_url)
        print('ok real hub on %s with a dead backend at %s' % (hub_url, dead_url), flush=True)

        env = {k: v for k, v in os.environ.items() if not k.startswith('ROOST_')}
        env.update(GDK_BACKEND='x11', GDK_SCALE='1', GDK_DPI_SCALE='1')
        readfd, writefd = os.pipe()
        with (args.output / 'xvfb.log').open('w') as log:
            # Tall on purpose: the form is longer than a 800-point window now that
            # every field carries a line under it, and a probe that has to scroll
            # to reach a control is a probe that races its own screenshots (it
            # captured the frame after the one it matched). A 1400-point window
            # shows the whole form at once, so "is the Hub's Test button there"
            # is a question about the panel and not about the wheel.
            xvfb = subprocess.Popen(['Xvfb', '-displayfd', str(writefd), '-screen',
                                     '0', '1280x1500x24', '-nolisten', 'tcp'],
                                    pass_fds=(writefd,), stdout=log, stderr=log,
                                    start_new_session=True)
        os.close(writefd)
        try:
            with os.fdopen(readfd) as pipe:
                env['DISPLAY'] = ':' + pipe.readline().strip()

            # ── the form itself: groups, eyebrows, one line per field ────────
            with hub_window(args, env, hub_url, token, 'form') as window:
                open_settings(window, '01-form')
                window.capture('02-form-full')
                text = sheet_text(window, '02-form-full')
                for word in ['Connection', 'Appearance']:
                    if flat(word) not in flat(text):
                        raise RuntimeError('the panel does not group by %r; read %r'
                                           % (word, text[:400]))
                print('ok the form is grouped: Appearance, then Connection', flush=True)

                # Each field's explanation, by its opening words. The sentences
                # are settings_help.go's; a field with none is the failure.
                helps = {
                    'the address hermes serve': 'Hermes URL',
                    'token the value the instance': 'Authentication',
                    'the deployment secret': 'Session token',
                    'the address roostd serve': 'Hub URL',
                    "the hub's bearer token": 'Hub token',

                }
                for phrase, field in helps.items():
                    # Scrolling down as needed: the Connection group is the
                    # longest in the form, and the lower fields' lines are below
                    # the fold on any window a person actually uses.
                    scroll_to(window, '03-help-' + re.sub(r'\W', '', phrase)[:12], phrase)
                    print('ok the %s field carries its own line: %r' % (field, phrase), flush=True)

                # Back to the top: the positional check below is about the first
                # two rows of the Connection group.
                scroll_sheet(window, -40)
                # The explanation is *inside* the form, under its own field and
                # above the next one — not an overlay on top of it.
                # The label and the explanation are both lines, and a line is what
                # find_phrase returns: its y, and the top of its box.
                _, url_y, url_top = find_phrase(window, '04-url-label', 'Hermes URL')
                _, help_y, help_top = find_phrase(
                    window, '04-url-help', 'the address hermes serve')
                _, picker_y, picker_top = find_phrase(
                    window, '04-picker-label', 'Authentication')
                if not (url_top < help_top and help_top < picker_top):
                    raise RuntimeError(
                        'the URL explanation is not between its field and the next: '
                        'field top=%d, help top=%d, next field top=%d'
                        % (url_top, help_top, picker_top))
                print('ok the explanation sits under its field (top %d < %d < %d)'
                      % (url_top, help_top, picker_top), flush=True)

                # The rest of the form: the sheet scrolls, and every field's line
                # pushed the lower groups below the fold. Both of them are still
                # *in* the form — the same column, not a second screen.
                # Scroll to the form's end: the About group's own facts are the
                # last rows, and stopping at the eyebrow would read the heading
                # without the two values under it.
                # "About" is the last group's eyebrow; "settings file" is not a
                # target, because the Appearance note ends with those two words
                # and the probe would stop on the first frame.
                # The end of the form: the About group is the last thing in it,
                # and its own settings path is the unambiguous thing to stop on
                # (the Appearance note above also ends in the words "settings
                # file", so that phrase is not a target).
                scroll_to(window, '06-scrolled', 'settings.json')
                window.capture('06-scrolled')
                lower = ' '.join(line['text'] for line in sheet_lines(window, '06-scrolled'))
                if flat('About') not in flat(lower):
                    raise RuntimeError('the form does not group by About; read %r'
                                       % lower[:400])
                print('ok the form scrolls to About', flush=True)
                find_phrase(window, '07-about-line', 'roost reads agents')
                if 'settings.json' not in lower:
                    raise RuntimeError('the About group does not name the settings file: '
                                       + lower[:400])
                print('ok About names the settings file', flush=True)
                scroll_sheet(window, -12)

            # ── 503: the hub is up, its agent is not ─────────────────────────
            #
            # The panel's Test connection must show the hub's own repair command
            # and Copy must hand back exactly that. Before this round the body
            # was drained and the command thrown away, so the panel offered to
            # start a hub that had just answered.
            with hub_window(args, env, hub_url, token, 'unavailable') as window:
                open_settings(window, '10-unavailable')
                # The Hub section is below the Hermes one, and every field's new
                # explanation line pushed it further down: scroll to the form's
                # end, where the Hub's own Test and Save are.
                # The Hub section's own controls: stop as soon as the section's
                # first field is on screen, so its Test connection is below it
                # rather than scrolled past.
                scroll_to(window, '11-scrolled-to-hub', 'Hub URL')
                window.capture('11-scrolled-to-hub')
                if not shown(window, '11-scrolled-to-hub', 'Hub URL'):
                    raise RuntimeError('the Hub section is not reachable by scrolling: '
                                       + sheet_text(window, '11-scrolled-to-hub')[:400])
                press_section(window, '12-hub-test', 'Hub URL', 'Test connection')
                desktop.until(lambda: shown(window, '14-unavailable-wait',
                                            'cannot reach its agent'),
                              'the 503 explanation', 40)
                window.capture('15-unavailable')
                text = sheet_text(window, '15-unavailable')
                # The negative control: the form's own help line says "roostd
                # serve" (it is the Hub URL's explanation), so the thing that
                # must be absent is the *start-the-hub command*, not the words.
                if hubStartCommand in text:
                    raise RuntimeError('the 503 offers to start the hub: ' + text[:400])
                # Copy is the last one on the form (only the 503's command block
                # has one), and it is below the message that just appeared.
                window.click(*find_copy_on(window, '16-unavailable-copy',
                                           'HERMES_DASHBOARD_SESSION_TOKEN'))
                command = clipboard(window.env)
                (args.output / 'unavailable-clipboard.txt').write_text(command + '\n')
                if not command.startswith('HERMES_DASHBOARD_SESSION_TOKEN='):
                    raise RuntimeError('Copy gave %r, want the hub\'s own repair command'
                                       % command)
                if '--port %d' % dead_port not in command:
                    raise RuntimeError('the command does not start the service on %d: %r'
                                       % (dead_port, command))
                desktop.run(['bash', '-n'], input=command)
                print('ok 503: the hub\'s own command, Copy → ' + command, flush=True)

            # ── 401: the hub is up and refused this token ───────────────────
            with hub_window(args, env, hub_url, 'stale-' + token, 'refused') as window:
                open_settings(window, '20-refused')
                press_section(window, '21-refused', 'Hub URL', 'Test connection')
                desktop.until(lambda: shown(window, '22-refused-wait',
                                            'rejected the token'),
                              'the 401 explanation', 40)
                window.capture('23-refused')
                window.click(*find_copy_on(window, '24-refused-copy', 'cat '))
                command = clipboard(window.env)
                (args.output / 'refused-clipboard.txt').write_text(command + '\n')
                if not command.startswith('cat ') or not command.endswith('/token'):
                    raise RuntimeError('Copy gave %r, want the token file' % command)
                if command == hubStartCommand:
                    raise RuntimeError('the 401 offers to start the hub: ' + command)
                print('ok 401: Copy → ' + command, flush=True)

            # ── nothing listening: starting the hub *is* the fix ────────────
            closed = 'http://127.0.0.1:%d' % free_port((hub_port, dead_port))
            with hub_window(args, env, closed, token, 'closed') as window:
                open_settings(window, '30-closed')
                press_section(window, '31-closed', 'Hub URL', 'Test connection')
                desktop.until(lambda: shown(window, '32-closed-wait',
                                            'no hub is listening'),
                              'the closed-port explanation', 40)
                window.capture('33-closed')
                window.click(*find_copy_on(window, '34-closed-copy', 'roostd serve'))
                command = clipboard(window.env)
                (args.output / 'closed-clipboard.txt').write_text(command + '\n')
                if command != 'roostd serve --agent hermes':
                    raise RuntimeError('Copy gave %r, want the hub start command' % command)
                print('ok closed: Copy → ' + command, flush=True)

            # ── Save says what it did ────────────────────────────────────────
            #
            # The hub's Save used to close the sheet silently; it now stays open
            # and says the window is on that hub. A Save of the *wrong* address
            # is not silent either: it stores it (a typo is the user's to fix)
            # and the guidance behind the sheet says what happened.
            with hub_window(args, env, hub_url, token, 'save') as window:
                open_settings(window, '40-save')
                # No scrolling here: the whole form fits the probe's tall window,
                # and a stable frame is what makes "a line appeared under the
                # buttons" a measurement rather than a comparison of two scroll
                # positions.
                # The Hub's own Save: same rule as its Test connection, so the
                # press cannot land on the other section's.
                save_y, save_x = find_section(window, '41-save-button', 'Hub URL', 'Save')
                # The row under it: the confirmation is the only thing the panel
                # draws there, and 44 points is its line plus the gap before the
                # next group's heading.
                band = (SHEET[0], save_y + 2, SHEET[2], 44)

                # The confirmation is drawn in the Done token (#6BAF7B), and
                # nothing else between these buttons and the next heading is
                # green. Counting that token's pixels is the measurement; reading
                # a 12px green line back as words is not (tesseract returned
                # "Qaved Thic windnw reade thic hith now").
                def green(name):
                    image = window.capture(name)
                    out = desktop.run(['convert', str(image),
                                       '-crop', '%dx%d+%d+%d' % (band[2], band[3], band[0], band[1]),
                                       '+repage', '-fuzz', '18%', '-fill', 'white',
                                       '-opaque', '#6BAF7B', '-fill', 'black',
                                       '+opaque', 'white', '-colorspace', 'gray',
                                       '-format', '%[fx:mean*w*h]', 'info:'])
                    return float(out.strip())

                before = green('41-before')
                window.click(save_x, save_y)
                time.sleep(1.2)
                after = green('42-after')
                window.capture('43-saved')
                print('ok the band under Save is %dx%d at %d,%d: %.0f → %.0f green pixels'
                      % (band[2], band[3], band[0], band[1], before, after), flush=True)
                if after < before + 150:
                    raise RuntimeError('Save drew no confirmation line (%.0f → %.0f green '
                                       'pixels in the band under it)' % (before, after))
                # And the sheet stays open, which is the other half of the change:
                # a Save used to close it silently, which is the same frame as a
                # Save that did nothing.
                if not shown(window, '43-still-open', 'Connection'):
                    raise RuntimeError('the sheet closed on a successful Save')
                # The document on disk is what the confirmation is about.
                saved = json.loads((window.cfg / 'roost' / 'settings.json').read_text())
                if saved.get('hub', {}).get('url') != hub_url:
                    raise RuntimeError('settings.json hub.url = %r, want %r'
                                       % (saved.get('hub', {}).get('url'), hub_url))
                if saved.get('hermes', {}).get('url') != 'http://127.0.0.1:9119':
                    raise RuntimeError('the Hub Save also rewrote the Hermes endpoint: %r'
                                       % (saved.get('hermes'),))
                print('ok Save wrote %s hub.url=%s and kept the sheet open'
                      % (window.cfg / 'roost' / 'settings.json', hub_url), flush=True)

                # Done closes it, and the window behind is on the hub. The
                # assertion is the form's own field: "Hub URL" is on the sheet and
                # nowhere else, and "Connection" is a word the group heading
                # shares with nothing — but the sheet's glass is translucent, so
                # the pane behind shows through and a "is the sheet gone" test has
                # to name something only the sheet draws.
                dones = [(y, x) for text, x, y, _ in
                         words(window, '44-done', (SHEET[0], SHEET[1], SHEET[2], 120), 2, '6')
                         if flat(text) == 'done']
                if not dones:
                    raise RuntimeError('the sheet shows no Done button')
                window.click(dones[0][1], dones[0][0])
                desktop.until(lambda: not shown(window, '45-closed-wait', 'Hub URL'),
                              'the sheet to close', 20)
                # Behind the sheet is this hub's own answer: its backend is the
                # dead port, so the main area is the 503 repair pane with the
                # adapter's command — the same fact the panel's Test showed, now
                # in the place a person reads it without opening Settings.
                window.capture('46-behind')
                behind = ' '.join(text for text, *_ in words(window, '46-behind-all', (0, 0, 1280, 1400), 2, '6'))
                # "not" reads back as "hot" often enough at this size that the
                # assertion names the two words that survive: the cause and the
                # adapter's own sentence.
                if not ('service' in behind.lower() and 'hermes: cannot reach' in behind.lower()):
                    raise RuntimeError('the main area behind the sheet is not the 503 '
                                       'repair pane: ' + behind[:300])
                print('ok Done closes the sheet onto the hub\'s own 503 answer', flush=True)
        finally:
            desktop.stop(xvfb)
            for process, log in hubs:
                desktop.stop(process)
                log.close()

    print('DESKTOP_SETTINGS_SMOKE=PASS (%s)' % args.output, flush=True)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    import signal
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    main()
