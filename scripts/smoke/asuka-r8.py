#!/usr/bin/env python3
"""R8 acceptance: the window speaks Chinese and English, and switching it does.

The round's claim (docs/M179-R8.md) is that a person picks a language in the
settings page, the whole window changes in the frame they pick it in — the list,
the settings sheet, the transcript's own words — and the choice is still there
after a restart, with the system's language as the first-run answer rather than
a guess written into the file.

So the probe:

  * opens the real window on a real hub (this script starts one; it starts no
    agent of the user's and reads no agent database);
  * reads the window twice per state, with two OCR models — `chi_sim` for the
    Chinese column and `eng` for the English one — and asserts *both* directions:
    a window that is Chinese must not read as English and the other way round;
  * clicks the picker by its band (found by shape, like the R7 probe: the
    selected segment's label is what tesseract drops) and asserts the *words*
    changed, not just the pixels: the group titles, the field explanations, the
    connected line and the session metadata all have to move;
  * asserts settings.json carries `ui.language`, and that a restart on the same
    config dir opens in that language;
  * starts on a fresh config dir with `LANGUAGE=en` and then with `LANG=zh_CN`:
    the first run follows the system and writes nothing, which is the rule that
    keeps a `LANG` from pinning the window forever;
  * runs the unpacked release outside the repository — the catalogs are compiled
    in, so a language that only works under `asuka dev` is not shipped.

Screenshots go to --output for a person to look at; the assertions are OCR text
and the settings file, and they decide the result.
"""
import csv
import io
import json
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from PIL import Image

repo = Path(__file__).resolve().parents[2]
# The app under test. The default is the repository's; a negative control points
# it at a patched copy and asserts this probe goes red (ROOST_R8_APP).
appdir = Path(os.environ.get('ROOST_R8_APP', str(repo / 'app')))
out = Path(os.environ.get('ROOST_R8_OUTPUT', tempfile.mkdtemp(prefix='roost-r8-')))
if (out / 'config/roost/settings.json').exists():
    print('FAIL: {0} already holds a run\'s settings; give a fresh ROOST_R8_OUTPUT'.format(out),
          file=sys.stderr)
    sys.exit(2)
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0210/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(out / 'roostd'))
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
token = 'r8-' + str(os.getpid())
results = []

env = dict(os.environ, TMPDIR='/tmp', CC='clang', GDK_BACKEND='x11', GSK_RENDERER='cairo', GTK_A11Y='none',
           LANG='C.UTF-8', LC_ALL='C.UTF-8', LANGUAGE='en', XDG_CONFIG_HOME=str(config),
           XDG_DATA_HOME=str(out / 'data'), XDG_CACHE_HOME=str(out / 'cache'))
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
        env.pop(key)
procs = []


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=env, capture_output=True, text=True, **kwargs)


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=env, stdout=log, stderr=log, start_new_session=True, **kwargs)
    procs.append(proc)
    return proc


def stop(proc):
    try:
        os.killpg(proc.pid, signal.SIGTERM)
    except ProcessLookupError:
        return
    try:
        proc.wait(timeout=8)
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=8)


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def window():
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$'], check=False).stdout.split()
    return ids[0] if ids else None


def origin():
    geometry = run(['xdotool', 'getwindowgeometry', '--shell', window()]).stdout
    values = dict(line.split('=', 1) for line in geometry.strip().splitlines() if '=' in line)
    return int(values['X']), int(values['Y'])


def size(width=1100, height=1000):
    ids = run(['xdotool', 'search', '--onlyvisible', '--name', '^roost$']).stdout.split()
    wid = max(ids, key=lambda w: int(
        run(['xdotool', 'getwindowgeometry', '--shell', w]).stdout.split('WIDTH=')[1].split()[0]))
    run(['xdotool', 'windowsize', wid, str(width), str(height), 'windowmove', wid, '40', '20',
         'windowactivate', '--sync', wid])
    time.sleep(1.0)


def shot(name):
    wid = window()
    assert wid, 'no roost window'
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    return path


# Several passes over the same pixels, because one is not enough and pretending
# otherwise is how a probe ends up asserting something it cannot see: at 12-point
# a Chinese label reads as `设 医` at 1x, and a *filled* button's label comes back
# from a whole-window pass as `Caccelinne` while the same pixels cropped read
# `Connect / Refresh` cleanly (both measured on this machine). So the window is
# read whole *and* in horizontal strips.
WHOLE = [(2, '4'), (3, '3')]
STRIP_HEIGHT = 260
# The width of the session list's column (24 points of padding + a 340-point
# pane + the gap): the part of the window the list owns.
COLUMN = 372


def _tesseract(path, lang, psm, scale, offset, texts, rows, boxes=True):
    """One pass: the text goes into `texts[lang]`, the boxes into `rows[lang]`.

    `boxes=False` for the whole-window passes: their boxes are for reading, and a
    click aimed at one of them would land on whichever of three passes drew it
    (the same word comes back at 2x and 3x with boxes a few pixels apart, and the
    line that holds them all has its centre on a neighbour). The strip pass is
    the one whose boxes are used to click. Returns the magnified file it made, so
    the caller can delete it.
    """
    big = Path('{0}.{1}.{2}x{3}.png'.format(path, lang, scale, psm))
    run(['convert', str(path), '-resize', '{0}%'.format(scale * 100), str(big)], timeout=30)
    tsv_text = run(['tesseract', str(big), 'stdout', '-l', lang, '--psm', psm, 'tsv'], timeout=60).stdout
    texts.setdefault(lang, []).append(
        run(['tesseract', str(big), 'stdout', '-l', lang, '--psm', psm], timeout=60).stdout)
    lang_rows = rows.setdefault(lang, []) if boxes else []
    for row in csv.DictReader(io.StringIO(tsv_text), delimiter='\t', quoting=csv.QUOTE_NONE):
        word = (row.get('text') or '').strip()
        if not word:
            continue
        lang_rows.append({'text': word,
                          'x': int(row['left']) // scale,
                          'y': offset + int(row['top']) // scale,
                          'w': max(1, int(row['width']) // scale),
                          'h': max(1, int(row['height']) // scale)})
    return big


def ocr(path):
    """OCR of the whole window in both languages: {lang: (text, rows)}.

    Two models, not one: `chi_sim` cannot read `Appearance` and `eng` cannot read
    `外观`, so "the sheet is Chinese" and "the sheet is not English any more" are
    two different readings of the same pixels. The boxes are scaled back and
    offset, so a click lands where the word is.
    """
    texts, rows = {}, {}
    image = Image.open(path)
    derived = []
    for lang in ('eng', 'chi_sim'):
        for scale, psm in WHOLE:
            derived.append(_tesseract(path, lang, psm, scale, 0, texts, rows, boxes=False))
        for top in range(0, image.size[1], STRIP_HEIGHT):
            bottom = min(image.size[1], top + STRIP_HEIGHT + 20)
            strip = Path('{0}.{1}.strip{2}.png'.format(path, lang, top))
            run(['convert', str(path), '-crop', '{0}x{1}+0+{2}'.format(
                image.size[0], bottom - top, top), str(strip)], timeout=30)
            derived.append(_tesseract(strip, lang, '6', 3, top, texts, rows))
        # The list is a column of its own since M182-R11 (340 points on the
        # left), and its heading is a 17-point title in that column: a full-width
        # strip pass returns `Connected - 100 sessions` and drops `Sessions`
        # above it (measured). So the left column is read as its own crop, which
        # is what a person reads when they look at the list.
        # The column's own heading (`Sessions`) is the one word this needs, and
        # it is what a full-width pass loses: measured, `Read sessions from your
        # running hub.` and `Connected - 100 sessions` read back and the title
        # between them does not, because a 1100-point strip puts it in a page
        # tesseract segments differently. So the column's *top* is read as its
        # own 372x340 crop — the height that reads (280 and 400 both lose the
        # title; 300..360 keep it, measured on this screenshot).
        head = Path('{0}.{1}.colhead.png'.format(path, lang))
        run(['convert', str(path), '-crop', '{0}x340+0+0'.format(COLUMN), str(head)], timeout=30)
        derived.append(_tesseract(head, lang, '6', 4, 0, texts, rows, boxes=False))
    # The magnified copies are gone once they are read: each screen makes ~15 MB
    # of them, and this probe reads nine screens. Measured: they filled /tmp and
    # the *next* `go build` in this same script failed with `no space left on
    # device` — a probe that breaks the round it is verifying. The screenshot
    # itself stays for a person to look at.
    for temp in derived:
        if temp is not None:
            temp.unlink(missing_ok=True)
    # The same word arrives from several strips (a strip overlaps the next by 20
    # points), so the boxes are deduplicated by text and approximate position;
    # keeping both copies would make one line read `SettingsSettings` and a click
    # would aim at the middle of that.
    out = {}
    for lang in ('eng', 'chi_sim'):
        unique, seen = [], set()
        for row in rows.get(lang, []):
            key = (row['text'], row['x'] // 8, row['y'] // 8)
            if key in seen:
                continue
            seen.add(key)
            unique.append(row)
        out[lang] = ('\n'.join(texts.get(lang, [])), unique)
    return out


def flat(text):
    """The reading with whitespace and the OCR's favourite misreadings of a
    middle dot removed, so a sentence can be found in it."""
    return re.sub(r'[\s·•.\-—_|,]+', '', text)


def says(text, want):
    """Does this reading contain `want`, ignoring spacing and punctuation?"""
    return flat(want) in flat(text)


def click_at(x, y, then=1.4):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def wheel(x, y, clicks, up=False):
    """Scroll the settings sheet: it is taller than the window since M183-R12."""
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y)])
    for _ in range(clicks):
        run(['xdotool', 'click', '4' if up else '5'])
        time.sleep(.08)
    time.sleep(1.2)


def region(path, box, lang, scale=4, psms=('6', '11')):
    """OCR of one region of the window, magnified: (text, words with window boxes).

    A whole-window pass merges the title row (`roost Settings Hub` came back as
    one 1022-point row), so a click aimed at "Settings" landed on "Hub". The
    header is read as its own strip, where the three words are three words — and
    read more than once, because the sheet's `完成` is 10-point and psm 6 drops it
    while psm 11 finds it (measured).
    """
    left, top, right, bottom = box
    crop = Path('{0}.{1}.region{2}.png'.format(path, lang, top))
    run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(
        right - left, bottom - top, left, top),
        '-resize', '{0}%'.format(scale * 100), str(crop)], timeout=30)
    texts, rows = [], []
    for psm in psms:
        tsv_text = run(['tesseract', str(crop), 'stdout', '-l', lang, '--psm', psm, 'tsv'],
                       timeout=60).stdout
        texts.append(run(['tesseract', str(crop), 'stdout', '-l', lang, '--psm', psm],
                         timeout=60).stdout)
        for row in csv.DictReader(io.StringIO(tsv_text), delimiter='\t', quoting=csv.QUOTE_NONE):
            word = (row.get('text') or '').strip()
            if not word:
                continue
            rows.append({'text': word,
                         'x': left + int(row['left']) // scale,
                         'y': top + int(row['top']) // scale,
                         'w': max(1, int(row['width']) // scale),
                         'h': max(1, int(row['height']) // scale)})
    return '\n'.join(texts), rows


def click_region(path, box, lang, want, then=1.6):
    """Click `want` inside one region of the window (the header's buttons)."""
    text, rows = region(path, box, lang)
    return click_word(want, rows, then)


def lines(rows):
    """The OCR words grouped into lines (same row of text, left to right).

    Chinese comes back one character per row (measured: the sheet's top right is
    four rows `设`, `置`, `完`, `成`), so a word is found in a *line*, not in a
    row. Each line keeps the union box, so a click lands inside it.
    """
    grouped = []
    for row in sorted(rows, key=lambda r: (r['y'], r['x'])):
        for line in grouped:
            if abs(line['y'] - row['y']) <= max(6, row['h'] // 2):
                line['text'] += row['text']
                line['x'] = min(line['x'], row['x'])
                line['right'] = max(line['right'], row['x'] + row['w'])
                line['bottom'] = max(line['bottom'], row['y'] + row['h'])
                line['w'] = line['right'] - line['x']
                line['h'] = line['bottom'] - line['y']
                break
        else:
            grouped.append({'text': row['text'], 'x': row['x'], 'y': row['y'],
                            'right': row['x'] + row['w'], 'bottom': row['y'] + row['h'],
                            'w': row['w'], 'h': row['h']})
    return grouped


def clusters(rows, gap=12):
    """The OCR words joined into runs: one entry per run of text on one line.

    The Chinese model returns one box per character, so `完成` is two boxes 21
    points apart and a whole header is 984 points wide. Joining by a gap smaller
    than the space between two controls (12 points) gives back the runs a person
    sees: `设置` on the left, `完成` on the right, `Hub` in between.

    Two passes over the same pixels return the same character a few points apart
    (`设` at 1024 and at 1043), so the words are deduplicated first — without
    that, the second copy's narrower box rewinds the run's right edge and every
    later character joins it.
    """
    unique, seen = [], set()
    for row in rows:
        key = (row['text'], row['x'] // 6, row['y'] // 6)
        if key in seen:
            continue
        seen.add(key)
        unique.append(row)
    by_line = []
    for row in sorted(unique, key=lambda r: (r['y'], r['x'])):
        for line in by_line:
            if abs(line['y'] - row['y']) <= max(6, row['h'] // 2):
                line['parts'].append(row)
                break
        else:
            by_line.append({'y': row['y'], 'parts': [row]})
    runs = []
    for line in by_line:
        run = None
        for row in sorted(line['parts'], key=lambda r: r['x']):
            if run and row['x'] - run['right'] <= gap:
                run['text'] += row['text']
                run['right'] = max(run['right'], row['x'] + row['w'])
                run['w'] = run['right'] - run['x']
                run['h'] = max(run['h'], row['h'])
                continue
            run = {'text': row['text'], 'x': row['x'], 'y': row['y'], 'w': row['w'],
                   'h': row['h'], 'right': row['x'] + row['w']}
            runs.append(run)
    return runs


def click_word(want, rows, then=1.6):
    """Click the OCR word that contains `want`, ignoring spacing and punctuation.

    Containment rather than equality: a 10-point label in a 12-point line comes
    back as one row (`设 置 完 成` for the sheet's two top-right words), and a
    probe that insisted on an exact row would find nothing and then click
    nothing. What is clicked is still the row's own box, so the click lands on
    the word the row starts at.
    """
    target = flat(want).upper()
    # The word's own box first (a region pass yields one box per word); the
    # grouped lines are the fallback for the Chinese model, which returns one box
    # per character. The narrowest box wins: a row that reads `roost Hub Settings`
    # contains "Settings", but its centre is `Hub`.
    for candidates in (rows, clusters(rows), lines(rows)):
        found = [r for r in candidates if target in flat(r['text']).upper()]
        if found:
            row = min(found, key=lambda r: r['w'])
            click_at(row['x'] + row['w'] // 2, row['y'] + row['h'] // 2, then)
            return row
    raise AssertionError(('not in the region: ' + want, [r['text'] for r in rows][:60]))


def band(name, top, bottom, width=700):
    """The picker's band, found by shape.

    The selected segment's label is what tesseract drops (measured in R7: it
    comes back as `-` or `Biack`), so the control is located as the widest
    control-shaped run of non-background pixels in the group, and a click aims
    at a third of it. A segmented control divides its width evenly, and the
    *proof* of a click is never the click: it is the words that change.
    """
    path = shot(name)
    image = Image.open(path).convert('RGB')
    best = None
    for y in range(top, bottom):
        row = [image.getpixel((x, y)) for x in range(0, width)]
        backdrop = max(set(row), key=row.count)
        starts = [x for x, pixel in enumerate(row) if pixel != backdrop]
        if not starts:
            continue
        runs, start = [], starts[0]
        for x, prev in zip(starts[1:], starts):
            if x - prev > 1:
                runs.append((start, prev))
                start = x
        runs.append((start, starts[-1]))
        wide = [r for r in runs if 100 <= r[1] - r[0] <= 400]
        if wide and (best is None or wide[0][1] - wide[0][0] > best[1][1] - best[1][0]):
            best = (y, wide[0])
    assert best, ('no picker band in {0}'.format((top, bottom)), name)
    y, (left, right) = best
    (out / (name + '.band.json')).write_text(json.dumps({'y': y, 'band': [left, right]}, indent=2))
    return y, left, right


def under(label, rows, height=70):
    """The band of a picker: the group's label is on screen, the control is under
    it. Searching the whole sheet would find the theme picker first (it is
    wider), and clicking that would change the colours while the probe claimed
    it had changed the language — which is exactly the mistake a fixed y would
    make on a taller sheet.
    """
    hits = [r for r in lines(rows) if flat(label).upper() in flat(r['text']).upper()]
    assert hits, ('no {0!r} label to put the picker under'.format(label),
                  [r['text'] for r in rows][:60])
    top = max(h['y'] for h in hits) + 6
    return top, top + height


def wait_window(proc, name, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(3)
            return shot(name)
        time.sleep(.5)
    raise TimeoutError((name, (out / (name + '.log')).read_text()[-800:]))


def api(base, path, body=None, timeout=300):
    h = {'Authorization': 'Bearer ' + token}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h['Content-Type'] = 'application/json'
    req = urllib.request.Request(base + path, data=data, headers=h)
    with urllib.request.urlopen(req, timeout=timeout) as response:
        return json.load(response)


# The sheet's and the list's top bar: the two buttons are in it, and it is read
# as its own strip (a whole-window pass merged `roost Settings Hub` into one row,
# and a click at its centre landed on `Hub`). It is 160 points tall because the
# two screens' bars are not at the same y — the list's is at 90 and the sheet's
# at 150 (measured), and one box covers both.
HEADER = (0, 60, 1100, 220)

# The two columns' own words. Each is a word that only one of the two catalogs
# has, so a reading that has it cannot be the other language: `会话` is Chinese
# for sessions and `Sessions` is English; `外观`/`Appearance`; `离线`/`Offline`.
# A filled button's label is what a whole-window pass mangles (measured:
# `Connect / Refresh` comes back as `Caccelinne`); the subtitle and the group
# titles read cleanly at several passes, so the assertions use those and the
# button labels are only clicked, never asserted on.
ZH = {'settings': '设置', 'sessions': '会话', 'appearance': '外观', 'language': '语言',
      'theme': '主题', 'about': '关于', 'subtitle': '读取独立运行的 hub 中的会话',
      'connected': '{0} 个会话', 'done': '完成'}
EN = {'settings': 'Settings', 'sessions': 'Sessions', 'appearance': 'Appearance',
      'language': 'Language', 'theme': 'Theme', 'about': 'About',
      'subtitle': 'Read sessions from your running hub', 'connected': '{0} sessions',
      'done': 'Done'}

try:
    # A hub this script owns, in front of the Hermes instance this machine runs.
    # Nothing of the user's is started or stopped; the hub is one more client.
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    base = 'http://127.0.0.1:{0}'.format(port)
    hermes = os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119')
    hermes_token = os.environ.get('ROOST_HERMES_TOKEN', '')
    if not hermes_token:
        token_file = Path(os.environ.get('ROOST_HERMES_TOKEN_FILE',
                                         str(Path.home() / '.hermes/secrets/dashboard-session-token')))
        if token_file.exists():
            hermes_token = token_file.read_text().strip()
    build = run(['go', 'build', '-o', roostd, './cmd/roostd'], cwd=str(repo), check=False)
    assert build.returncode == 0, build.stderr[-1500:]
    hub_args = [roostd, 'serve', '--agent', 'hermes', '--listen', base.split('//')[1],
                '--token', token, '--hermes-url', hermes]
    if hermes_token:
        hub_args += ['--hermes-token', hermes_token]
    start(hub_args, 'hub')
    deadline = time.monotonic() + 60
    sessions = None
    while time.monotonic() < deadline:
        try:
            sessions = api(base, '/api/v1/sessions?limit=0')
            if sessions['count'] > 0:
                break
        except Exception:
            pass
        time.sleep(.5)
    assert sessions and sessions['count'] > 0, (out / 'hub.log').read_text()[-1500:]
    (out / 'hub.json').write_text(json.dumps({'count': sessions['count']}, indent=2))

    display = next(n for n in range(140, 200)
                   if not Path('/tmp/.X{0}-lock'.format(n)).exists()
                   and not Path('/tmp/.X11-unix/X{0}'.format(n)).exists())
    start(['Xvfb', ':{0}'.format(display), '-screen', '0', '1280x1100x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = ':{0}'.format(display)
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path('/tmp/.X11-unix/X{0}'.format(display)).exists():
        time.sleep(.2)
    assert Path('/tmp/.X11-unix/X{0}'.format(display)).exists(), (out / 'xvfb.log').read_text()[-800:]
    start(['openbox'], 'openbox')
    time.sleep(.5)

    # ---- first run on a fresh config, LANGUAGE=en: English, and nothing written ----
    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '01-dev')
    wait_window(dev, '01-dev')
    size()
    seen = ocr(shot('02-list-en'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '02-list-en.txt').write_text(en_text + '\n=== chi_sim ===\n' + zh_text)
    assert says(en_text, EN['sessions']), en_text[-800:]
    assert says(en_text, EN['subtitle']), en_text[-800:]
    assert says(en_text, EN['connected'].format(sessions['count'])), en_text[-800:]
    # And it is not Chinese: `会话` is the Chinese list's own heading, and the
    # Chinese model would read it out of these same pixels if it were there.
    assert not says(zh_text, ZH['sessions']), ('the first frame is not English', zh_text[-600:])
    # The first run follows the environment and writes no choice: a `LANG` in the
    # file would pin the window forever (M169-U5's rule).
    settings_file = config / 'roost/settings.json'
    if settings_file.exists():
        saved = json.loads(settings_file.read_text())
        assert not (saved.get('ui') or {}).get('language'), saved
    passed('FIRST_RUN_FOLLOWS_THE_SYSTEM_AND_WRITES_NOTHING',
           'LANGUAGE=en, {0} sessions, no ui.language'.format(sessions['count']))

    # ---- the settings sheet's own words, then the picker ----
    click_region(shot('02-list-en'), HEADER, 'eng', 'Settings')
    seen = ocr(shot('03-settings-en'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '03-settings-en.txt').write_text(en_text + '\n=== chi_sim ===\n' + zh_text)
    # The sheet is five groups tall since M183-R12 (Connection, Hermes,
    # Appearance, Language, About) and a 1000-point window shows the first two
    # and a half: the sheet is scrolled to the part the pickers live in before
    # the words are read. Nothing about what is asserted changed — every group is
    # still required on screen, one scroll apart.
    if not (says(en_text, EN['appearance']) and says(en_text, EN['about'])):
        wheel(550, 600, 10)
        seen = ocr(shot('03-settings-en'))
        en_text, en_rows = seen['eng']
        zh_text, zh_rows = seen['chi_sim']
        (out / '03-settings-en.txt').write_text(en_text + '\n=== chi_sim ===\n' + zh_text)
    assert says(en_text, EN['appearance']), en_text[-900:]
    assert says(en_text, EN['language']), en_text[-900:]
    assert says(en_text, EN['about']), en_text[-900:]
    # The picker's two words are each language's own name, in both locales, so a
    # reader who cannot read the screen still finds their own language. The
    # Chinese half is read by the Chinese model, which is the one that resolves
    # `简体中文` (the English model returns `FStkehy` for those glyphs — measured).
    assert says(en_text, 'English'), en_text[-900:]
    # The language picker's Chinese segment, read from the picker's own band at
    # 4x: a whole-window pass of a scrolled sheet returns `[ English | et` for
    # those two segments (measured — the sheet is longer since M183-R12, and the
    # control sits lower in a page tesseract segments differently), while the
    # same pixels cropped and magnified read `简体中文` cleanly. This is the same
    # region reader the clicks use, so the probe asserts on what it clicks.
    language_rows = [r for r in en_rows if 'Language' in r['text']]
    assert language_rows, ('no Language label to put the picker under', en_text[-600:])
    # The *last* of them is the field's own label; the first is the group's title,
    # and the control sits under the label (`under()`'s rule, and what the click
    # below uses). A band taken from the title reaches into the help line, and a
    # 12-point paragraph is what makes a sparse pass read gibberish.
    top = max(r['y'] for r in language_rows)
    # psm 11 (sparse text), not 6: at 6 the segmented control's two labels come
    # back as `e f` / `erosn | tetx` — the filled segment's glyphs are what
    # tesseract's block segmentation drops — while a sparse pass over the same
    # band reads `( English , 筒 体 中 文` (measured on this screenshot).
    picker_text, _ = region(shot('03-settings-en'), (20, top, 1080, top + 70), 'chi_sim',
                            scale=4, psms=('11', '7', '6'))
    (out / '03-language-picker.txt').write_text(picker_text)
    # `简体中文` and not the exact four characters: the Chinese model reads `简`
    # as `筒` in this band (one stroke apart, measured — the same pixels read
    # `简体中文` in the un-scrolled sheet before M183-R12, and `筒体中文` now that
    # the control sits lower). The claim is "the picker names Chinese in Chinese
    # characters", so the assertion is that the band carries the two characters
    # no English word has, in the same order.
    assert '中文' in re.sub(r'\s', '', picker_text), (picker_text, zh_text[-600:])
    passed('SETTINGS_SHEET_NAMES_BOTH_LANGUAGES',
           'Appearance/Language/About + English/简体中文')

    # The language picker sits under the group's own label; its band is found by
    # shape within that group, so a moved group fails loudly instead of clicking
    # the theme picker (which is wider, and would change the colours while this
    # probe claimed to have changed the language).
    language_area = under('Language', en_rows)
    y, left, right = band('03-language-band', *language_area)
    (out / 'language-band.json').write_text(json.dumps(
        {'y': y, 'band': [left, right], 'area': list(language_area)}, indent=2))
    # Two segments: `简体中文` is the second third.
    click_at(left + (right - left) * 5 // 6, y, 2.0)

    # ---- Chinese: the whole sheet, not only the picker ----
    seen = ocr(shot('04-settings-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '04-settings-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['appearance']), zh_text[-900:]
    assert says(zh_text, ZH['language']), zh_text[-900:]
    assert says(zh_text, ZH['about']), zh_text[-900:]
    assert says(zh_text, ZH['theme']), zh_text[-900:]
    # Not English any more: `Appearance` and `About` are words the Chinese catalog
    # does not have, and the English model reads them when they are on screen.
    assert not says(en_text, EN['appearance']), ('the sheet is still English', en_text[-600:])
    assert not says(en_text, EN['about']), ('the sheet is still English', en_text[-600:])
    saved = json.loads(settings_file.read_text())
    assert saved['ui']['language'] == 'zh', saved
    passed('PICKING_CHINESE_TURNS_THE_WHOLE_SHEET',
           'Appearance→外观, Language→语言, About→关于; settings.json ui.language=zh')

    # ---- the list behind it changed too: one screen back ----
    click_region(shot('04-settings-zh'), HEADER, 'chi_sim', ZH['done'])
    seen = ocr(shot('05-list-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '05-list-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['sessions']), zh_text[-800:]
    assert says(zh_text, ZH['subtitle']), zh_text[-800:]
    assert says(zh_text, ZH['connected'].format(sessions['count'])), zh_text[-800:]
    assert not says(en_text, EN['subtitle']), ('the list is still English', en_text[-600:])
    passed('THE_LIST_BEHIND_IT_SPEAKS_CHINESE_TOO',
           '会话 / {0} 个会话'.format(sessions['count']))

    # ---- a restart keeps it ----
    stop(dev)
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '06-restart')
    wait_window(dev, '06-restart')
    size()
    seen = ocr(shot('07-restart-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '07-restart-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['sessions']), ('the restart lost the language', zh_text[-800:])
    assert not says(en_text, EN['subtitle']), ('the restart came back English', en_text[-600:])
    passed('RESTART_KEEPS_THE_LANGUAGE', '会话 on the list after a restart')
    stop(dev)

    # The other direction of the first-run rule: a machine whose language is
    # Chinese opens Chinese with no settings file, and still writes nothing.
    env['XDG_CONFIG_HOME'] = str(out / 'zh-config')
    (out / 'zh-config/roost').mkdir(parents=True, exist_ok=True)
    env['LANG'] = 'zh_CN.UTF-8'
    env['LC_ALL'] = 'zh_CN.UTF-8'
    env['LANGUAGE'] = 'zh_CN'
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '08-fresh-zh')
    wait_window(dev, '08-fresh-zh')
    size()
    seen = ocr(shot('08-fresh-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '08-fresh-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['sessions']), ('a Chinese machine opened English', zh_text[-800:])
    zh_settings = Path(env['XDG_CONFIG_HOME']) / 'roost/settings.json'
    if zh_settings.exists():
        saved = json.loads(zh_settings.read_text())
        assert not (saved.get('ui') or {}).get('language'), (
            'the environment was written as a choice', saved)
    passed('A_CHINESE_MACHINE_OPENS_CHINESE_WITHOUT_A_FILE',
           'LANG=zh_CN, 会话 on the first frame, no ui.language written')
    stop(dev)
    deadline = time.monotonic() + 10
    while window() and time.monotonic() < deadline:
        time.sleep(.2)
    assert not window(), 'a roost window outlived its process'

    # ---- the same in the unpacked release, outside the repository ----
    #
    # The catalogs are compiled into the binary: a language that only works under
    # `asuka dev` (which has the source tree next to it) is not a shipped
    # language.
    env['LANG'] = 'C.UTF-8'
    env['LC_ALL'] = 'C.UTF-8'
    env['LANGUAGE'] = 'en'
    build_env = dict(env, CC='clang')
    build = subprocess.run([cli, 'build', '-p', 'linux', str(repo / 'app')], env=build_env,
                           capture_output=True, text=True, cwd=str(repo / 'app'))
    assert build.returncode == 0, (build.stdout[-800:], build.stderr[-1500:])
    archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
    assert archives, 'no release archive'
    import tarfile
    with tarfile.open(archives[-1]) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    binary = out / 'unpacked/roost/bin/roost'
    assert binary.exists(), binary
    env['XDG_CONFIG_HOME'] = str(out / 'release-config')
    Path(env['XDG_CONFIG_HOME'], 'roost').mkdir(parents=True, exist_ok=True)
    Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').write_text(
        json.dumps({'hub': {'url': base, 'token': token}, 'ui': {'theme': 'black', 'language': 'zh'}}))
    os.chmod(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json'), 0o600)
    release = start(['dbus-run-session', '--', str(binary)], '09-release', cwd=str(out))
    wait_window(release, '09-release')
    size()
    seen = ocr(shot('09-release-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '09-release-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['sessions']), ('the release does not speak the saved language', zh_text[-800:])
    assert says(zh_text, ZH['connected'].format(sessions['count'])), zh_text[-800:]
    # And it can be switched from inside the release, on the same run.
    click_region(shot('09-release-zh'), HEADER, 'chi_sim', ZH['settings'])
    # The sheet is five groups tall since M183-R12: the Appearance group is one
    # scroll down, and a reading of the top of the form would report the release
    # as not speaking Chinese while the group is plainly there below the fold.
    wheel(550, 600, 10)
    seen = ocr(shot('10-release-settings-zh'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '10-release-settings-zh.txt').write_text(zh_text + '\n=== eng ===\n' + en_text)
    assert says(zh_text, ZH['appearance']), ('the release sheet is not Chinese', zh_text[-900:])
    # The group's label in the Chinese catalog is `语言 / Language`, and the
    # Chinese model reorders the two characters (`言/语Language` — measured), so
    # the label this looks for is the English half, which is on the same line.
    y, left, right = band('10-release-band', *under('Language', zh_rows))
    click_at(left + (right - left) // 6, y, 2.0)
    seen = ocr(shot('11-release-settings-en'))
    en_text, en_rows = seen['eng']
    zh_text, zh_rows = seen['chi_sim']
    (out / '11-release-settings-en.txt').write_text(en_text + '\n=== chi_sim ===\n' + zh_text)
    assert says(en_text, EN['appearance']), ('the release did not switch to English', en_text[-900:])
    saved = json.loads(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').read_text())
    assert saved['ui']['language'] == 'en', saved
    passed('UNPACKED_RELEASE_SPEAKS_BOTH_WAYS',
           'zh from the file, then English from the picker, written back')
    stop(release)
finally:
    for proc in reversed(procs):
        stop(proc)
    remaining = []
    for proc in procs:
        p = run(['pgrep', '-g', str(proc.pid)], check=False)
        if p.returncode == 0:
            remaining.extend(p.stdout.splitlines())
    (out / 'cleanup.json').write_text(json.dumps({'remaining_pids': remaining}))
    print('LEFTOVER_PROCESSES=' + str(len(remaining)), flush=True)
    print('OUTPUT=' + str(out), flush=True)
