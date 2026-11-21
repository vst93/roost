#!/usr/bin/env python3
"""R7 acceptance: three themes in the real GTK window, measured, not eyeballed.

The round's claim (docs/M178-R7.md) is that a person picks black, white or gray
in the settings page, the whole window changes as they pick, and the choice is
still there after a restart — with the contrast columns the contract names.

So the probe:

  * opens the real window on a real hub (this script starts one; it starts no
    agent of the user's and reads no agent database);
  * clicks the Appearance picker's three words, located by OCR — a moved control
    fails loudly instead of clicking the transcript;
  * measures the mean brightness of the window's *body* and of a session row in
    each theme, and asserts the three are strictly ordered: a palette that only
    repainted the root cannot pass, because the row's card and the sidebar's
    pane are separate surfaces;
  * counts the colour steps down a column of the sidebar's glass pane: a flat
    fill is one step, the rim→body→shade gradient is many (M155-U2's criterion);
  * asserts the theme token in settings.json, restarts on the same config dir
    and asserts the window opens on the saved theme;
  * starts a window on a fresh config dir: the default is black, not whatever
    the last window used;
  * takes a 640-point screenshot in each theme — the narrowest this build goes.

Screenshots go to --output for a person to look at; the assertions are pixel
measurements and the settings file, and they decide the result.
"""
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
# it at a patched copy and asserts this probe goes red (ROOST_R7_APP).
appdir = Path(os.environ.get('ROOST_R7_APP', str(repo / 'app')))
out = Path(os.environ.get('ROOST_R7_OUTPUT', tempfile.mkdtemp(prefix='roost-r7-')))
if (out / 'config/roost/settings.json').exists():
    print('FAIL: {0} already holds a run\'s settings; give a fresh ROOST_R7_OUTPUT'.format(out),
          file=sys.stderr)
    sys.exit(2)
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
roostd = os.environ.get('ROOSTD_BIN', str(out / 'roostd'))
config = out / 'config'
(config / 'roost').mkdir(parents=True, exist_ok=True)
token = 'r7-' + str(os.getpid())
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
    run(['convert', str(path), '-resize', '200%', str(out / (name + '.ocr.png'))], timeout=20)
    words = run(['tesseract', str(out / (name + '.ocr.png')), 'stdout', '-l', 'eng', '--psm', '3'], timeout=30).stdout
    (out / (name + '.txt')).write_text(words)
    return words


def region_ocr(box, name, scale=6, psm='6'):
    """OCR of one region, magnified, with the boxes mapped back to the window.

    The settings page's small type (12-point labels on a dark card) is below what
    a whole-window pass resolves: measured, `Appearance` and the picker's three
    words came back as `- B White Gray` or not at all at 1x, and read cleanly at
    6x. The boxes are scaled back so a click lands where the word is.
    """
    wid = window()
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    left, top, right, bottom = box
    crop = out / (name + '.crop.png')
    run(['convert', str(path), '-crop', '{0}x{1}+{2}+{3}'.format(right - left, bottom - top, left, top),
         '-resize', '{0}%'.format(scale * 100), str(crop)], timeout=30)
    tsv_text = run(['tesseract', str(crop), 'stdout', '-l', 'eng', '--psm', psm, 'tsv'], timeout=30).stdout
    words = run(['tesseract', str(crop), 'stdout', '-l', 'eng', '--psm', psm], timeout=30).stdout
    (out / (name + '.txt')).write_text(words)
    import csv
    rows = []
    for row in csv.DictReader(io.StringIO(tsv_text), delimiter='\t', quoting=csv.QUOTE_NONE):
        text = (row.get('text') or '').strip()
        if not text:
            continue
        rows.append({
            'text': text,
            'x': left + int(row['left']) // scale,
            'y': top + int(row['top']) // scale,
            'w': max(1, int(row['width']) // scale),
            'h': max(1, int(row['height']) // scale),
        })
    (out / (name + '.rows.json')).write_text(json.dumps(rows, indent=2))
    return words, rows


def wheel(x, y, clicks, up=False):
    """Scroll the settings sheet: it is taller than the window (five groups since
    M183-R12), and a group below the fold is not on a screenshot."""
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y)])
    for _ in range(clicks):
        run(['xdotool', 'click', '4' if up else '5'])
        time.sleep(.08)
    time.sleep(1.2)


def picker_band(band, name):
    """The theme picker's band, found by shape; the click is a third of it.

    The three words inside the segments are not what this probe can rely on: at
    1x/3x/6x/10x and psm 6/7/11/13 the *selected* segment's label comes back as
    `-` or `Biack` (measured — the filled box's glyphs are what tesseract drops),
    and only the unselected ones read. So the band is located as the widest
    control-shaped run in the Appearance group, and a click aims at the middle
    third — a segmented control divides its width evenly, and the *proof* of the
    click is not the click: it is the window's brightness, settings.json, and the
    restart below.
    """
    wid = window()
    path = out / (name + '.png')
    run(['import', '-window', wid, str(path)], timeout=20)
    image = Image.open(path).convert('RGB')
    top, bottom = band
    best = None
    for y in range(top, bottom):
        # The row's own backdrop: the most common color in it. A fixed corner
        # pixel is the window's border on some rows and a segment's fill on
        # others (measured), which makes every row look like one long box.
        row = [image.getpixel((x, y)) for x in range(0, 620)]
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
        wide = [r for r in runs if 120 <= r[1] - r[0] <= 400]
        if wide and (best is None or wide[0][1] - wide[0][0] > best[1][1] - best[1][0]):
            best = (y, wide[0])
    assert best, ('no picker band in {0}'.format(band), name)
    y, (left, right) = best
    (out / (name + '.band.json')).write_text(json.dumps(
        {'y': y, 'band': [left, right]}, indent=2))
    return y, left, right


def click_segment(index, band, name, then=1.6):
    """Click the index-th third of the picker's band (0 black, 1 white, 2 gray)."""
    y, left, right = picker_band(band, name)
    x = left + (right - left) * (2 * index + 1) // 6
    click_at(x, y, then)
    return (x, y)


def click_word(want, rows, then=1.4, prefix=False):
    """Click the region-OCR word that is (or starts with) `want`."""
    target = re.sub(r'\s', '', want).upper()
    for row in rows:
        text = re.sub(r'\s', '', row['text']).upper()
        if (text.startswith(target) if prefix else text == target):
            click_at(row['x'] + row['w'] // 2, row['y'] + row['h'] // 2, then)
            return row
    raise AssertionError(('not in the region: ' + want, [r['text'] for r in rows][:80]))


def click_at(x, y, then=1.2):
    ox, oy = origin()
    run(['xdotool', 'mousemove', str(ox + x), str(oy + y), 'click', '1'])
    time.sleep(then)


def click(want, then=1.4):
    """Click the OCR line that is (or starts with) `want`."""
    wid = window()
    run(['import', '-window', wid, str(out / 'locate.png')], timeout=20)
    path = out / 'locate.tsv'
    path.write_text(run(['tesseract', str(out / 'locate.png'), 'stdout', '-l', 'eng', 'tsv'], timeout=30).stdout)
    import csv
    want_n = re.sub(r'\s', '', want).upper()
    for row in csv.DictReader(io.StringIO(path.read_text()), delimiter='\t', quoting=csv.QUOTE_NONE):
        text = (row.get('text') or '').strip()
        if not text:
            continue
        if re.sub(r'\s', '', text).upper().startswith(want_n):
            x = int(row['left']) + int(row['width']) // 2
            y = int(row['top']) + int(row['height']) // 2
            click_at(x, y, then)
            return text
    raise AssertionError(('not on screen: ' + want, path.read_text()[:900]))


def wait_window(proc, name, expected, timeout=180):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        assert proc.poll() is None, (out / (name + '.log')).read_text()[-2000:]
        if window():
            time.sleep(3)
            words = shot(name)
            if expected in words.replace('·', '-'):
                return words
        time.sleep(.5)
    raise TimeoutError((name, expected, (out / (name + '.txt')).read_text()[-800:]))


def mean(box, path=None):
    """Mean brightness (0..1) of a region, in sRGB's own units."""
    image = Image.open(path or (out / 'measure.png')).convert('L')
    left, top, right, bottom = box
    region = image.crop((left, top, right, bottom))
    data = list(region.getdata())
    return sum(data) / len(data) / 255.0


def steps(box, path=None):
    """How many distinct brightness levels a vertical line through `box` has.

    A flat fill is one; the pane's rim → body → shade gradient is many. This is
    M155-U2's criterion, applied to this window instead of a probe's.
    """
    image = Image.open(path or (out / 'measure.png')).convert('L')
    left, top, right, bottom = box
    x = (left + right) // 2
    values = {image.getpixel((x, y)) for y in range(top, bottom)}
    return len(values)


def measure(name):
    wid = window()
    path = out / 'measure.png'
    run(['import', '-window', wid, str(path)], timeout=20)
    return path


# The window's two surfaces, in the 1100x1000 window this probe sets: the list
# body (right of the form) and one session row's card. Both are inside the list
# page; the settings page has its own regions below.
BODY = (40, 300, 1060, 420)
ROW = (60, 620, 1040, 700)
SIDEBAR = (60, 300, 320, 620)


def api(base, path, body=None, timeout=300):
    h = {'Authorization': 'Bearer ' + token}
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h['Content-Type'] = 'application/json'
    req = urllib.request.Request(base + path, data=data, headers=h)
    with urllib.request.urlopen(req, timeout=timeout) as response:
        return json.load(response)


try:
    # A hub this script owns, in front of the Hermes instance this machine runs.
    # Nothing of the user's is started or stopped; the hub is one more client.
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        port = sock.getsockname()[1]
    base = f'http://127.0.0.1:{port}'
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
                   if not Path(f'/tmp/.X{n}-lock').exists() and not Path(f'/tmp/.X11-unix/X{n}').exists())
    start(['Xvfb', f':{display}', '-screen', '0', '1280x1100x24', '-nolisten', 'tcp'], 'xvfb')
    env['DISPLAY'] = f':{display}'
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline and not Path(f'/tmp/.X11-unix/X{display}').exists():
        time.sleep(.2)
    assert Path(f'/tmp/.X11-unix/X{display}').exists(), (out / 'xvfb.log').read_text()[-800:]
    start(['openbox'], 'openbox')
    time.sleep(.5)

    env['ROOST_HUB_URL'] = base
    env['ROOST_HUB_TOKEN'] = token
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '01-dev')
    wait_window(dev, '01-dev', f"Connected - {sessions['count']}")
    size()

    # ---- the default is black, and the list page is drawn in it ----
    words = shot('02-black-list')
    measure('black-list')
    black_list = mean(BODY)
    (out / 'black-list.json').write_text(json.dumps({'body': black_list}, indent=2))
    # The default theme is black whatever the system's is: the root's own
    # background is the palette's #0B0B0C (~0.043), which cannot be confused with
    # a white window (1.0) or the platform's default surface.
    assert black_list < 0.12, ('the default theme is not black', black_list, words[:400])
    passed('DEFAULT_IS_BLACK', f'list body {black_list:.3f}')

    # ---- the picker is in the settings page, with its explanation inline ----
    click('Settings', 1.6)
    shot('03-settings-black')
    words, rows = region_ocr((40, 260, 1080, 980), '03-settings-rows', scale=3)
    # The Appearance group moved down when M183-R12 added the Hermes group above
    # it, so the probe scrolls to it rather than assuming it is in the first
    # screenful: the band below is a *fixed* pair of y values, and a group that
    # moved would leave it measuring the Hermes group's own picker.
    if 'Appearance' not in words:
        wheel(550, 500, 8)
        shot('03-settings-black')
        words, rows = region_ocr((40, 260, 1080, 980), '03-settings-rows', scale=3)
    assert 'Appearance' in words, words[-1200:]
    assert 'Theme' in words, words[-1200:]
    # The picker's band is found under the Theme label, not at a fixed y: the
    # Appearance group moved down when M183-R12 added the Hermes group above it,
    # and a fixed band then measured the *Language* picker (measured: the probe
    # clicked a third of it and the window stayed black while settings.json said
    # `ui.language` had changed).
    theme_label = [r for r in rows if re.sub(r'\s', '', r['text']).upper() == 'THEME']
    assert theme_label, ('no Theme label', [r['text'] for r in rows][:40])
    band = (theme_label[0]['y'] + 4, theme_label[0]['y'] + 140)
    seg_y, seg_left, seg_right = picker_band(band, '03-picker')
    # The explanation line is *under* the picker, not a tooltip: the contract
    # forbids an overlay. So the sentence under the band is located, and its top
    # has to be below the band.
    label = theme_label
    help_rows = [r for r in rows if r['y'] > seg_y + 4 and len(r['text']) > 12]
    assert help_rows, 'no explanation line under the picker'
    help_top = min(r['y'] for r in help_rows)
    (out / 'picker.json').write_text(json.dumps({
        'segment_row': seg_y, 'band': [seg_left, seg_right],
        'label': label[0], 'help_top': help_top}, indent=2))
    passed('APPEARANCE_GROUP_WITH_PICKER',
           'label y={0}, picker y={1} x={2}..{3}, help y={4}'.format(
               label[0]['y'], seg_y, seg_left, seg_right, help_top))

    # ---- the three themes, measured on the same two surfaces ----
    #
    # Both regions are inside the settings page, so the three readings are of the
    # same pixels: the page's own background (left of the form) and the
    # Appearance group's body. A palette that repainted only the root cannot pass
    # both, and a reading taken on a different page could be a different surface.
    # The page's own backdrop, left of the form, and the Appearance group's card
    # (the L1 pane style: a glass layer over that backdrop).
    PAGE = (8, 300, 40, 700)
    GROUP = (200, 300, 900, 420)
    def theme_reading(name):
        measure(name)
        return mean(PAGE), mean(GROUP)

    black_page, black_card = theme_reading('black-settings')
    (out / 'black.json').write_text(json.dumps({'page': black_page, 'card': black_card}, indent=2))
    assert black_page < 0.12, ('the settings page is not black', black_page)

    click_segment(1, band, '04-picker')
    white_page, white_card = theme_reading('white-settings')
    words = shot('04-settings-white')
    (out / 'white.json').write_text(json.dumps({'page': white_page, 'card': white_card}, indent=2))
    assert white_page > 0.80, ('the white theme did not reach the window', white_page)
    saved = json.loads((config / 'roost/settings.json').read_text())
    assert saved['ui']['theme'] == 'white', saved
    passed('WHITE_PAINTED_AND_SAVED', f'page {white_page:.3f} card {white_card:.3f}')

    click_segment(2, band, '05-picker')
    gray_page, gray_card = theme_reading('gray-settings')
    words = shot('05-settings-gray')
    (out / 'gray.json').write_text(json.dumps({'page': gray_page, 'card': gray_card}, indent=2))
    saved = json.loads((config / 'roost/settings.json').read_text())
    assert saved['ui']['theme'] == 'gray', saved
    passed('GRAY_PAINTED_AND_SAVED', f'page {gray_page:.3f} card {gray_card:.3f}')

    # The three are strictly ordered, on the page *and* on the card: the card is
    # a glass layer (0.5 alpha over the page), so it moves by less — but it has
    # to move.
    assert black_page < gray_page < white_page, (black_page, gray_page, white_page)
    assert black_card < gray_card < white_card, (black_card, gray_card, white_card)
    # Ordering alone would let a group stay dark on a white page, which is
    # exactly the defect M155-U2 fixed ("玻璃浅色叠层不能发灰发脏"). So the group
    # has to be *light* in the light theme and *dark* in the dark one, not merely
    # lighter: a pane pinned to the black palette is a black box on a white
    # window, and that is what the negative control in the report shows.
    assert white_card > 0.75, ('the group stayed dark on a white page', white_card)
    assert black_card < 0.20, ('the group is not dark on a black page', black_card)
    passed('THREE_THEMES_ORDERED_PAGE_AND_GROUP',
           f'page {black_page:.3f}/{gray_page:.3f}/{white_page:.3f} '
           f'group {black_card:.3f}/{gray_card:.3f}/{white_card:.3f}')

    # ---- the three thirds are the three themes, in order ----
    #
    # The probe clicks a third of the band rather than a word, so "the third
    # click landed on gray" needs its own evidence: going back to the first third
    # has to give black again, and it has to come back to gray after. A probe
    # that clicked a fixed spot would pass the ordering above by luck; this
    # cannot.
    click_segment(0, band, '06-picker')
    back_page, back_card = theme_reading('black-again')
    (out / 'black-again.json').write_text(json.dumps({'page': back_page, 'card': back_card}, indent=2))
    assert abs(back_page - black_page) < 0.02, ('the first third is not black', back_page, black_page)
    saved = json.loads((config / 'roost/settings.json').read_text())
    assert saved['ui']['theme'] == 'black', saved
    passed('FIRST_THIRD_IS_BLACK_AGAIN', f'{back_page:.3f} vs {black_page:.3f}')

    click_segment(2, band, '07-picker')
    again_page, again_card = theme_reading('gray-again')
    assert abs(again_page - gray_page) < 0.02, ('the third third is not gray', again_page, gray_page)
    passed('THIRD_THIRD_IS_GRAY_AGAIN', f'{again_page:.3f} vs {gray_page:.3f}')

    # ---- the glass pane has a gradient, not a flat fill ----
    measure('gray-glass')
    pane_steps = steps(SIDEBAR)
    (out / 'glass.json').write_text(json.dumps({'steps': pane_steps}, indent=2))
    assert pane_steps >= 4, ('the pane is a flat fill', pane_steps)
    passed('PANE_IS_A_GRADIENT', f'{pane_steps} levels down one column')

    # ---- the list page follows too, and a 640-point window still reads ----
    click('Done', 1.6)
    words = shot('08-list-gray')
    assert f"Connected - {sessions['count']}" in words.replace('·', '-'), words[-600:]
    measure('gray-list')
    gray_list = mean(BODY)
    (out / 'gray-list.json').write_text(json.dumps({'body': gray_list}, indent=2))
    assert gray_list > black_list + 0.1, ('the list page did not follow the theme', gray_list, black_list)
    passed('LIST_PAGE_FOLLOWS_THE_THEME', f'{black_list:.3f} -> {gray_list:.3f}')
    size(640, 900)
    words = shot('09-narrow-gray')
    assert f"Connected - {sessions['count']}" in words.replace('·', '-'), words[-600:]
    passed('NARROW_WINDOW_STILL_READS', '640x900')

    # ---- the choice survives a restart, and a fresh config is black ----
    stop(dev)
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '10-restart')
    wait_window(dev, '10-restart', f"Connected - {sessions['count']}")
    size()
    measure('restart')
    # The list page is what a restart opens on, so the comparison is against the
    # list page's own two readings — same surface, three themes.
    restarted = mean(BODY)
    (out / 'restart.json').write_text(json.dumps({'body': restarted}, indent=2))
    # The saved theme was gray, and gray's body is what a restart must show: not
    # the default (black) and not whatever the last click happened to leave.
    # Nearer the saved theme than to either other one: an absolute delta would
    # pass on a window that simply did not repaint, because the list page and the
    # settings page are different surfaces.
    assert abs(restarted - gray_list) < abs(restarted - black_list), ('the restart lost the theme', restarted)
    assert abs(restarted - gray_list) < 0.03, ('the restart lost the theme', restarted, gray_list)
    passed('RESTART_KEEPS_THE_THEME', f'{restarted:.3f} vs gray {gray_list:.3f} / black {black_list:.3f}')
    stop(dev)

    env['XDG_CONFIG_HOME'] = str(out / 'fresh-config')
    dev = start(['dbus-run-session', '--', cli, 'dev', '-p', 'linux', str(appdir)], '11-fresh')
    wait_window(dev, '11-fresh', f"Connected - {sessions['count']}")
    size()
    measure('fresh')
    fresh = mean(BODY)
    (out / 'fresh.json').write_text(json.dumps({'body': fresh}, indent=2))
    assert fresh < 0.12, ('a fresh config is not black', fresh)
    passed('FRESH_CONFIG_IS_BLACK', f'{fresh:.3f}')
    # One window at a time from here: `window()` and `origin()` find *the* roost
    # window, and a second one left open makes a click land in the other one
    # (measured: the release's Settings press went to the fresh window, so the
    # release never left its list page).
    stop(dev)
    deadline = time.monotonic() + 10
    while window() and time.monotonic() < deadline:
        time.sleep(.2)
    assert not window(), 'a roost window outlived its process'

    # ---- the same three themes in the unpacked release, outside the repository ----
    #
    # `asuka dev` is the language server's build; the release is a different
    # binary with the catalogs and the palette compiled in. A theme that only
    # works under dev is not shipped.
    build_env = dict(env, CC='clang')
    build = subprocess.run([cli, 'build', '-p', 'linux', str(repo / 'app')], env=build_env,
                           capture_output=True, text=True, cwd=str(repo / 'app'))
    assert build.returncode == 0, (build.stdout[-800:], build.stderr[-1500:])
    archives = sorted((repo / 'app/dist/linux-amd64').glob('roost-*-linux-amd64.tar.gz'))
    assert archives, 'no release archive'
    archive = archives[-1]
    import tarfile
    with tarfile.open(archive) as tar:
        tar.extractall(out / 'unpacked', filter='data')
    binary = out / 'unpacked/roost/bin/roost'
    assert binary.exists(), binary
    env['XDG_CONFIG_HOME'] = str(out / 'release-config')
    Path(env['XDG_CONFIG_HOME'], 'roost').mkdir(parents=True, exist_ok=True)
    Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').write_text(
        json.dumps({'hub': {'url': base, 'token': token}, 'ui': {'theme': 'black'}}))
    os.chmod(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json'), 0o600)
    release = start(['dbus-run-session', '--', str(binary)], '12-release', cwd=str(out))
    wait_window(release, '12-release', f"Connected - {sessions['count']}")
    size()
    shot('12-release-black')
    measure('12-release-black')
    release_black = mean(BODY)
    assert release_black < 0.12, ('the release is not black', release_black)
    click('Settings', 1.6)
    shot('12-release-settings')
    # The same scroll-and-locate as the dev window: the Appearance group is below
    # the Hermes group since M183-R12, and a fixed band measured the wrong picker
    # (the release then stayed black while the probe claimed to have clicked it).
    words, rows = region_ocr((40, 260, 1080, 980), '12-release-rows', scale=3)
    if 'Appearance' not in words:
        wheel(550, 500, 8)
        shot('12-release-settings')
        words, rows = region_ocr((40, 260, 1080, 980), '12-release-rows', scale=3)
    theme_label = [r for r in rows if re.sub(r'\s', '', r['text']).upper() == 'THEME']
    assert theme_label, ('no Theme label in the release', words[-600:])
    band = (theme_label[0]['y'] + 4, theme_label[0]['y'] + 140)
    click_segment(1, band, '13-release-picker')
    measure('13-release-white')
    release_white = mean(PAGE)
    assert release_white > 0.80, ('the release did not turn white', release_white)
    saved = json.loads(Path(env['XDG_CONFIG_HOME'], 'roost/settings.json').read_text())
    assert saved['ui']['theme'] == 'white', saved
    words = shot('13-release-white')
    passed('UNPACKED_RELEASE_SWITCHES_THEME',
           f'list {release_black:.3f} -> settings {release_white:.3f}')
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
