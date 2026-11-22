#!/usr/bin/env python3
"""U12: a sudo/secret prompt answered in the window, on real pixels.

The experience axis' third item is "answer in a tap" (docs/POSITIONING.md §1).
Two of the three request shapes had a control already: an approval has the
service's labels (M175/M209), a clarify has one field per question (M177). The
third — `sudo` and `secret` — is *one string*, and until this round the panel
answered it with a sentence: "roost cannot answer this one — open the agent's
own window."

That sentence was already stale when it was written. `app/net`'s `value` has
carried `{"value": …}` since M177-R6b, the hub's route has accepted it since
M58-H30, and `roostd approve --value` has driven it end to end. What was missing
was the field. This probe reads the three facts a unit test cannot see:

  * the card draws a *masked* field with the prompt's own command above it, on
    the card, inside the conversation (not a dialog, not a floating layer);
  * typing a value and pressing Reply sends exactly one `{"value": …}` to the
    fixture, with the string verbatim, and the request then leaves pending;
  * the value is not on screen after it landed — a password left in a field is
    a password on the next screen a person shares.

And one negative control: a build whose field reports nothing (`on change`
removed) must send nothing, because a press with an empty value is a skip the
hub 400s and the person would read it as "the press failed".

Real `internal/hub` in front of a scripted backend (`scripts/fakehub`), real
GTK window, temp `XDG_CONFIG_HOME`, loopback only. Nothing touches the user's
machine: no agent process is started, no `~/.hermes` is read.

Usage: python3 scripts/smoke/desktop-sudo.py [--output DIR] [--control]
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
import tempfile
import time
import urllib.request

from PIL import Image

repo = Path(__file__).resolve().parents[2]
token = 'u12-' + str(os.getpid())
results = []
procs = []
env = {}
out = None


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def failed(name, detail):
    results.append(name + ' (FAIL)')
    (out / 'results.json').write_text(json.dumps(results, indent=2))
    print(name + '=FAIL  ' + detail, file=sys.stderr, flush=True)
    raise SystemExit(1)


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=kwargs.pop('env', env), capture_output=True,
                          text=True, **kwargs)


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=kwargs.pop('env', env), stdout=log,
                                stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc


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


# ---- the window -----------------------------------------------------------

def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
              check=False).stdout.split()
    return ids[0] if ids else None


def place(width=1360, height=1420):
    for wid in run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'],
                   check=False).stdout.split():
        geometry = run(['xdotool', 'getwindowgeometry', '--shell', wid], check=False).stdout
        values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
        if int(values.get('WIDTH', '0')) <= 100:
            continue
        run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid,
             '20', '20', 'windowactivate', '--sync', wid], check=False)
        time.sleep(1.2)
        return wid
    return None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(l.split('=', 1) for l in geometry.strip().splitlines() if '=' in l)
    return int(values['X']), int(values['Y'])


def shot(name):
    wid = window()
    if not wid:
        failed(name, 'no roost window')
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=30)
    return path


STRIP = 300


def ocr(path):
    """(text, words with window-pixel boxes) — the two passes M210/M212 used.

    Whole-window reads find the 13–15 point headings; the 3x strips find the
    11–12 point card text and are the only source of click boxes.
    """
    texts, rows = [], []
    image = Image.open(path)
    for scale, psm in ((2, '4'), (3, '3')):
        big = out / ('{0}.{1}-{2}.png'.format(path.stem, scale, psm))
        run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', psm],
                         timeout=60).stdout)
        big.unlink(missing_ok=True)
    for top in range(0, image.size[1], STRIP):
        bottom = min(image.size[1], top + STRIP + 24)
        strip = out / ('{0}.strip{1}.png'.format(path.stem, top))
        run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
            image.size[0], bottom - top, top), str(strip)], timeout=30)
        big = out / ('{0}.strip{1}.3x.png'.format(path.stem, top))
        run(['convert', str(strip), '-resize', '300%', str(big)], timeout=30)
        texts.append(run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6'],
                         timeout=60).stdout)
        tsv = run(['tesseract', str(big), 'stdout', '-l', 'eng', '--psm', '6', 'tsv'],
                  timeout=60).stdout
        for row in csv.DictReader(io.StringIO(tsv), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': int(row['left']) // 3,
                         'y': top + int(row['top']) // 3,
                         'w': max(1, int(row['width']) // 3),
                         'h': max(1, int(row['height']) // 3)})
        strip.unlink(missing_ok=True)
        big.unlink(missing_ok=True)
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 8, row['y'] // 8)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    unique.sort(key=lambda r: (r['y'], r['x']))
    return '\n'.join(texts), unique


def flat(text):
    return re.sub(r'[\s·•.\-—_|,]+', '', text)


def says(text, want):
    return flat(want) in flat(text)


def word(rows, want, left=0, right=1400, top=None, bottom=None):
    for r in rows:
        if r['text'].strip().lower() != want.lower():
            continue
        if not (left <= r['x'] <= right):
            continue
        if top is not None and r['y'] < top:
            continue
        if bottom is not None and r['y'] > bottom:
            return None
        return r
    return None


def any_word(rows, want, left=0, right=1400, top=None, bottom=None):
    """The first row containing `want` as a word (OCR splits phrases)."""
    for r in rows:
        if want.lower() not in r['text'].strip().lower():
            continue
        if not (left <= r['x'] <= right):
            continue
        if top is not None and r['y'] < top:
            continue
        if bottom is not None and r['y'] > bottom:
            return None
        return r
    return None


def click_at(x, y, then=1.0):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def api(path, base):
    request = urllib.request.Request(base + path, headers={'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(request, timeout=10) as response:
        return json.load(response)


def fake_state(base):
    with urllib.request.urlopen(base + '/__fake/state', timeout=10) as response:
        return json.load(response)


def read_window(name):
    path = shot(name)
    text, rows = ocr(path)
    (out / (name + '.txt')).write_text(text)
    (out / (name + '.rows.json')).write_text(json.dumps(rows, indent=2))
    return text, rows


def accent_runs(path, y_from=0, y_to=None):
    """Wide accent-filled rectangles, as (left, top, right, bottom).

    The Reply button is `prominent` — a filled accent surface with its label in
    `onAccent`. OCR reads nothing of a white word on the accent colour (measured
    in this panel already, docs/M177-R6b.md §3: the Answer button's box came back
    empty at every scale). Colour is what is actually distinctive about it, so it
    is found by colour and the *label* is proved by the button being the only
    such run on the card.
    """
    image = Image.open(path).convert('RGB')
    width, height = image.size
    y_to = height if y_to is None else y_to
    rows = {}
    for y in range(y_from, y_to, 2):
        xs = [x for x in range(0, width, 2)
              if (lambda p: p[2] > 150 and p[2] - p[0] > 40)(image.getpixel((x, y)))]
        if len(xs) >= 20 and xs[-1] - xs[0] > 40:
            rows[y] = (xs[0], xs[-1])
    if not rows:
        return []
    ys = sorted(rows)
    bands, band = [], [ys[0]]
    for y in ys[1:]:
        if y - band[-1] <= 8:
            band.append(y)
        else:
            bands.append(band)
            band = [y]
    bands.append(band)
    return [(min(rows[y][0] for y in b), min(b), max(rows[y][1] for y in b), max(b))
            for b in bands]


def transcript_boundary(rows):
    """The y of the transcript's own count line ("N events · agent").

    It is what separates the card (above) from the pane's own controls — the
    composer's send circle is accent too and sits below it.
    """
    for r in rows:
        if r['text'].strip().lower() == 'events':
            return r['y']
    return None


# ---- the checks -----------------------------------------------------------

# The fixture's own words (scripts/fakehub/main.go, the default pending set).
# Spelled out here so this file fails on the screen, not on a shared constant.
TITLE = 'deploy the staging build'
COMMAND = 'sudo systemctl restart nginx'
REQUEST = 'req-sudo'
PLACEHOLDER = 'The value this prompt asks for'
REPLY = 'Reply'
VALUE = 'U12-SECRET-77213'


def open_the_conversation(rows):
    """Open the fixture's session: the card lives inside the conversation.

    The panel is above the transcript, so a card exists only after a session is
    open (app/transcript.asuka mounts ApprovalPanel there). The row's *title* is
    the press target — the labels on the row answer approvals, not this.
    """
    title = any_word(rows, 'staging')
    if title is None:
        failed('THE_CARD_IS_IN_THE_CONVERSATION',
               'no session title on the list to open: %r' % (rows[:12],))
    click_at(title['x'] + title['w'] // 2, title['y'] + title['h'] // 2, then=3.0)
    text, after = read_window('02-open')
    if not says(text, 'Back to sessions'):
        failed('THE_CARD_IS_IN_THE_CONVERSATION',
               'the conversation did not open: %r' % (text[-700:],))
    return text, after


def read_band(name, top, bottom, left=380, right=1360, scale=4, psm='7'):
    """OCR one tight band at high zoom.

    The 3x strips that find row text are too wide for the field's 12-point grey
    placeholder: measured this round, the placeholder was legible in a 990-point
    crop and absent from the same band inside a 4080-point strip. A band is what
    a placeholder needs — and tesseract is sensitive to a few points of padding
    on a band this thin (measured: +0/+12 points of top padding read `e e`,
    +4 read the sentence), so `field_text` below tries a few and takes the first
    reading that has words in it. That is not a relaxed criterion: the criterion
    is "the field's own words are on the Reply row", and a crop that OCR cannot
    read at all is a crop that proves nothing either way.
    """
    path = out / (name + '.png')
    band = out / ('{0}.band{1}-{2}.png'.format(name, top, bottom))
    run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(
        right - left, bottom - top, left, top), '+repage',
        '-resize', '{0}%'.format(scale * 100), str(band)], timeout=60)
    text = run(['tesseract', str(band), 'stdout', '-l', 'eng', '--psm', psm],
               timeout=60).stdout
    band.unlink(missing_ok=True)
    return text


def field_text(name, reply, want):
    """The Reply row, read across its whole width, or "".

    The row and not just the field: tesseract needs the line's full extent to
    find a 12-point grey placeholder (measured this round — the same band
    cropped to end just before the button read `e e` at every zoom and padding,
    and read the sentence once the crop ran to the window's edge). The criterion
    is unchanged: the field's own words, on the row the button is on.
    """
    readings = []
    for pad in (0, 4, 8):
        for psm in ('7', '6'):
            text = read_band(name, reply[1] - 12 + pad, reply[3] + 12,
                             left=380, right=1360, scale=4, psm=psm)
            readings.append(text.strip())
            if says(text, want):
                return text
    (out / (name + '.field.txt')).write_text('\n---\n'.join(readings))
    return ''


def card_reply(name):
    """The card's Reply, as a box, from its colour.

    Returns (left, top, right, bottom) of the one wide accent run above the
    transcript's count line. A run *below* that line is the composer's own send
    circle — measured in this panel's clarify round, where a probe aiming at the
    lowest accent run pressed send instead of Answer.
    """
    text, rows = read_window(name)
    boundary = transcript_boundary(rows)
    if boundary is None:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'no transcript count line to bound the card: %r' % (text[-900:],))
    runs = [r for r in accent_runs(out / (name + '.png'), y_to=boundary - 6)]
    if not runs:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'no filled control above the transcript: %r' % (text[-900:],))
    # The lowest one above the line: the field's row is the card's last row, and
    # the approval card above has its own filled row higher up.
    return max(runs, key=lambda r: r[3])


def check_card(name='03-card'):
    """The card: the service's command, a value prompt, a field, a Reply."""
    text, rows = read_window(name)
    # The command is one monospace line, OCR'd as words: anchor on `systemctl`,
    # which the session title and the approval's prompt do not say.
    command = any_word(rows, 'systemctl')
    if command is None:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'the sudo command is not on the card: %r' % (text[-900:],))
    # The prompt line names the kind of thing being asked for.
    prompt = any_word(rows, 'password')
    if prompt is None:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'no value prompt line on the card: %r' % (text[-900:],))
    reply = card_reply(name)
    # The field's own words, read off the Reply row: the placeholder says what
    # this prompt wants. `value` alone is not an anchor — the prompt line above
    # says "needs a value from you", and a press aimed at that word lands on a
    # paragraph, not a field (measured this round: 0 replies, nothing typed).
    band = field_text(name, reply, PLACEHOLDER)
    if not band:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'the Reply row has no field placeholder (%r); read: %r; card: %r'
               % (PLACEHOLDER, band, text[-900:]))
    field = {'x': 400, 'y': reply[1] + 8, 'w': max(60, reply[0] - 420),
             'h': max(20, reply[3] - reply[1] - 16)}
    if reply[1] <= command['y']:
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'the Reply button is above the command (%r vs %r)' % (reply, command))
    # The old sentence must be gone: it said roost could not answer this one,
    # and it would now be a lie next to a field.
    if says(text, "roost cannot answer this one"):
        failed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
               'the card still says it cannot be answered: %r' % (text[-900:],))
    passed('THE_CARD_ASKS_FOR_A_VALUE_WITH_A_FIELD',
           'command at y=%d, prompt at y=%d, the field placeholder on the Reply row %r'
           % (command['y'], prompt['y'], reply))
    return rows, field, reply


def main():
    global out, env
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, default=None)
    parser.add_argument('--control', action='store_true',
                        help="also run a copy whose field reports nothing, and require the "
                             "press to send nothing")
    parser.add_argument('--asuka', default=os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka'))
    args = parser.parse_args()
    out = args.output or Path(tempfile.mkdtemp(prefix='roost-u12-'))
    out.mkdir(parents=True, exist_ok=True)
    config = out / 'config'
    (config / 'roost').mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo',
               GTK_A11Y='none', LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en',
               XDG_CONFIG_HOME=str(config), XDG_DATA_HOME=str(out / 'data'),
               XDG_CACHE_HOME=str(out / 'cache'))
    for key in list(env):
        if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
            env.pop(key)

    try:
        fakehub = out / 'fakehub'
        build = run(['go', 'build', '-o', str(fakehub), './scripts/fakehub'], cwd=str(repo),
                    check=False)
        if build.returncode != 0:
            failed('the fixture builds', build.stderr[-1500:])

        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        base = 'http://127.0.0.1:%d' % port
        start([str(fakehub), '--listen', '127.0.0.1:%d' % port, '--token', token], 'fakehub')
        deadline = time.monotonic() + 60
        pending = None
        while time.monotonic() < deadline:
            try:
                pending = api('/api/v1/approvals', base)
                break
            except Exception:
                time.sleep(.3)
        if pending is None:
            failed('the fixture answers', 'no /api/v1/approvals from ' + base)
        # The hub's own words, not this file's: one of the three pending requests
        # is a sudo prompt that wants a value and offers no choices.
        sudo = [a for a in pending['approvals'] if a.get('request_id') == REQUEST]
        if len(sudo) != 1 or not sudo[0].get('wants_value') or sudo[0].get('choices'):
            failed('the fixture answers',
                   'wanted one value prompt %r, got %r' % (REQUEST, pending))
        passed('the fixture answers', '3 pending, %s wants a value (%r)'
               % (REQUEST, sudo[0].get('prompt')))

        settings = config / 'roost/settings.json'
        settings.write_text(json.dumps({'hub': {'url': base, 'token': token},
                                        'ui': {'theme': 'black'}}))
        os.chmod(settings, 0o600)

        display = next(n for n in range(200, 260)
                       if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                       and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
        start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1440x1500x24', '-nolisten', 'tcp'],
              'xvfb')
        env['DISPLAY'] = ':{0}'.format(display)
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
            time.sleep(.2)
        start(['openbox'], 'openbox')
        time.sleep(.5)

        dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(repo / 'app')],
                    '01-dev')
        deadline = time.monotonic() + 300
        while time.monotonic() < deadline and window() is None:
            time.sleep(1)
        if window() is None:
            failed('the window opens on the fixture', (out / '01-dev.log').read_text()[-1200:])
        place()
        time.sleep(3)
        passed('the window opens on the fixture', 'display %s, hub :%d' % (env['DISPLAY'], port))

        text, rows = read_window('01-list')
        if not says(text, TITLE):
            failed('THE_CARD_IS_IN_THE_CONVERSATION',
                   'the fixture session is not on screen: %r' % (text[-700:],))
        text, rows = open_the_conversation(rows)
        passed('THE_CARD_IS_IN_THE_CONVERSATION',
               'the conversation is open (Back to sessions on screen)')

        rows, field, reply = check_card()

        # ---- typing a value and pressing Reply sends it, once, verbatim ----
        click_at(field['x'] + field['w'] // 2, field['y'] + field['h'] // 2, then=.6)
        run(['xdotool', 'type', '--delay', '14', VALUE])
        time.sleep(.8)
        typed, typed_rows = read_window('04-typed')
        # A masked field draws bullets, not letters: the criterion is that the
        # value is *not* legible, and that Reply is still there. Both are read off
        # the screen rather than assumed.
        if VALUE.lower() in typed.lower():
            failed('A_TYPED_VALUE_IS_MASKED_ON_SCREEN',
                   'the value is legible on screen: %r' % (typed[-700:],))
        reply = card_reply('04-typed')
        passed('A_TYPED_VALUE_IS_MASKED_ON_SCREEN',
               'the typed value is not legible; the filled Reply is still at %r' % (reply,))

        click_at((reply[0] + reply[2]) // 2, (reply[1] + reply[3]) // 2, then=1.0)
        state = None
        deadline = time.monotonic() + 20
        while time.monotonic() < deadline:
            state = fake_state(base)
            if any(c.get('kind') == 'reply' for c in state['calls']):
                break
            time.sleep(.5)
        replies = [c for c in (state or {'calls': []})['calls'] if c.get('kind') == 'reply']
        if len(replies) != 1:
            failed('ONE_PRESS_SENDS_THE_VALUE',
                   '%d reply call(s) after one press: %r' % (len(replies), state))
        call = replies[0]
        if call.get('id') != REQUEST or call.get('value') != VALUE:
            failed('ONE_PRESS_SENDS_THE_VALUE', 'the fixture was asked %r' % (call,))
        # The other two routes must not have been used: a value is not a choice
        # and not a clarify's map, and the hub refuses the wrong body.
        wrong = [c for c in state['calls'] if c.get('kind') in ('approve', 'answer')]
        if wrong:
            failed('ONE_PRESS_SENDS_THE_VALUE', 'the wrong route was used: %r' % (wrong,))
        left = sorted(p['request_id'] for p in (fake_state(base)['pending'] or []))
        if REQUEST in left:
            failed('ONE_PRESS_SENDS_THE_VALUE', 'still pending: %r' % (left,))
        (out / '05-fake-state.json').write_text(json.dumps(fake_state(base), indent=2))
        passed('ONE_PRESS_SENDS_THE_VALUE',
               'exactly one reply(%s, %r); pending is now %r' % (REQUEST, VALUE, left))

        # ---- the value does not stay on screen ----
        time.sleep(2)
        after, after_rows = read_window('06-after')
        if VALUE.lower() in after.lower():
            failed('THE_VALUE_LEAVES_THE_SCREEN',
                   'the value is still on screen after it landed: %r' % (after[-700:],))
        # The card itself is gone (the hub says the request is no longer
        # pending), which is what makes the absence above meaningful: a card that
        # vanished with the value still typed somewhere would pass the first half.
        if any_word(after_rows, 'systemctl'):
            failed('THE_VALUE_LEAVES_THE_SCREEN',
                   'the sudo card is still on screen after the answer: %r' % (after[-700:],))
        passed('THE_VALUE_LEAVES_THE_SCREEN',
               'no value on screen, and the answered card is gone')

        # ---- the control: a field that reports nothing sends nothing ----
        if args.control:
            stop(dev)
            deadline = time.monotonic() + 10
            while window() and time.monotonic() < deadline:
                time.sleep(.2)
            with socket.socket() as sock:
                sock.bind(('127.0.0.1', 0))
                port2 = sock.getsockname()[1]
            base2 = 'http://127.0.0.1:%d' % port2
            start([str(fakehub), '--listen', '127.0.0.1:%d' % port2, '--token', token], 'fakehub-control')
            deadline = time.monotonic() + 60
            while time.monotonic() < deadline:
                try:
                    if api('/api/v1/approvals', base2)['count'] == 3:
                        break
                except Exception:
                    pass
                time.sleep(.3)
            settings.write_text(json.dumps({'hub': {'url': base2, 'token': token},
                                            'ui': {'theme': 'black'}}))
            os.chmod(settings, 0o600)
            patched = out / 'app-value-blind'
            shutil.copytree(repo / 'app', patched,
                            ignore=shutil.ignore_patterns('dist', '.generated'))
            source = (patched / 'approvals.asuka').read_text()
            # Remove the *reporting* half: the field still shows what is typed
            # (it owns its text), but the panel never hears it, so the value it
            # would send is "" — the shape M177-R6b measured on the clarify
            # fields before they were fixed.
            broken, count = re.subn(
                r'\n        on change\(t\) \{\n          text = t\n          status = ""\n        \}',
                '\n        on change(t) { status = "" }', source)
            if count != 1:
                failed('THE_CONTROL_SENDS_NOTHING', '%d substitutions in approvals.asuka' % count)
            (patched / 'approvals.asuka').write_text(broken)
            dev = start(['dbus-run-session', '--', args.asuka, 'dev', '-p', 'linux', str(patched)],
                        '07-dev-control')
            deadline = time.monotonic() + 300
            while time.monotonic() < deadline and window() is None:
                time.sleep(1)
            place()
            time.sleep(3)
            text, control_rows = read_window('07-control-list')
            text, control_rows = open_the_conversation(control_rows)
            control_reply = card_reply('07-control-list')
            band = field_text('07-control-list', control_reply, PLACEHOLDER)
            if not band:
                failed('THE_CONTROL_SENDS_NOTHING',
                       'the control draws no field either, so this proves nothing: %r'
                       % (band,))
            field = {'x': 400, 'y': control_reply[1] + 8,
                     'w': max(60, control_reply[0] - 420),
                     'h': max(20, control_reply[3] - control_reply[1] - 16)}
            click_at(field['x'] + field['w'] // 2, field['y'] + field['h'] // 2, then=.6)
            run(['xdotool', 'type', '--delay', '14', VALUE])
            time.sleep(.8)
            # The control's field reports nothing, so the value on the wire is
            # "" and the button is disabled — `asuka test` refuses to tap a
            # disabled control, and a real GTK window simply ignores the press.
            # Pressing anyway is the honest thing to do: a *live* button with an
            # empty body is exactly the bug this control is looking for.
            click_at((control_reply[0] + control_reply[2]) // 2,
                     (control_reply[1] + control_reply[3]) // 2, then=1.0)
            time.sleep(3)
            control_state = fake_state(base2)
            replies = [c for c in control_state['calls'] if c.get('kind') == 'reply']
            if replies:
                failed('THE_CONTROL_SENDS_NOTHING',
                       'the blind field still sent a value: %r' % (replies,))
            if REQUEST not in [p['request_id'] for p in (control_state['pending'] or [])]:
                failed('THE_CONTROL_SENDS_NOTHING',
                       'the control emptied the request, so the press landed anyway')
            (out / '08-control-state.json').write_text(json.dumps(control_state, indent=2))
            passed('THE_CONTROL_SENDS_NOTHING',
                   'the same press sent 0 reply call(s); the request is still pending — the '
                   'field is what makes the press a value')

        print('screenshots in ' + str(out), flush=True)
        (out / 'results.json').write_text(json.dumps(results, indent=2))
        print('U12=PASS %d checks' % len(results), flush=True)
    finally:
        for proc in reversed(procs):
            stop(proc)


if __name__ == '__main__':
    main()
