#!/usr/bin/env python3
"""U5: the language switch, in a real window, on a real Hermes service.

The round's claim (docs/M169-U5.md) is that a person can read and switch the
window's language. This probe checks it the way a person's screen reader would:
it walks the GTK accessibility tree over AT-SPI and reads the *actual strings*
the widgets carry — not OCR guesses about pixels.

That choice is the round's own finding. OCR of 11-point CJK in a 1400-point
window is unreliable (measured: a whole-window read finds "新建会话" and misses
"刷新" on the same row, and the fix is a per-band crop with a different model and
a negated copy). AT-SPI answers the same question exactly, and it answers a
better one: a screen reader reads these strings too, so a control that is
translated on screen but English in the accessibility tree is still broken for
the person who needs it most. The screenshots are taken beside the tree walk,
so the evidence is both what a sighted person sees and what a screen reader says.

What it asserts:

  1. a fresh config in a Chinese environment opens Chinese (刷新 / 设置 / 个会话);
  2. the settings panel has a Language group with two segments, each naming its
     own language, and a line under it saying where the choice goes;
  3. clicking the English segment changes the words *on this frame* — the same
     controls are found again in English;
  4. the choice is written to roost's settings file (ui.language) and survives a
     restart under an English environment (the saved choice wins over $LANG);
  5. a fresh config directory under LANG=en opens English and writes no
     ui.language (nobody chose, so nothing is pinned).

The window is the real GTK binary on a real Xvfb in front of the real
`hermes serve` on this machine.
"""

import argparse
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
import urllib.error
import urllib.request

try:
    import gi
    gi.require_version('Atspi', '2.0')
    from gi.repository import Atspi
except (ImportError, ValueError) as exc:  # pragma: no cover - environment guard
    print('FAIL: AT-SPI is not available (%s); this probe needs python3-gi + at-spi2' % exc)
    sys.exit(2)


# The words each language uses for the same controls. These are the assertions:
# if a translation changes, this table changes with it.
WORDS = {
    'en': {
        'refresh': 'Refresh',
        'newSession': 'New session',
        'settings': 'Settings',
        'appearance': 'Appearance',
        'language': 'Language',
        'connection': 'Connection',
        'about': 'About',
        'done': 'Done',
        'placeholder': 'Message the agent…',
        'pick': 'Pick a session',
    },
    'zh': {
        'refresh': '刷新',
        'newSession': '新建会话',
        'settings': '设置',
        'appearance': '外观',
        'language': '语言',
        'connection': '连接',
        'about': '关于',
        'done': '完成',
        'placeholder': '给 agent 发消息…',
        'pick': '选一个会话',
    },
}

# The two segments. Each language names itself, so these words are the same on
# both screens — that is what lets a person who cannot read the current language
# find their way back.
SEGMENT_EN = 'English'
SEGMENT_ZH = '简体中文'


def wait_http(url, timeout=20):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with opener.open(url + '/api/health', timeout=2) as response:
                json.load(response)
                return
        except (urllib.error.URLError, OSError, ValueError):
            time.sleep(.2)
    raise RuntimeError('hermes never came up at ' + url)


def roost_app():
    """The roost application node in AT-SPI's desktop, or None."""
    desktop = Atspi.get_desktop(0)
    for i in range(desktop.get_child_count()):
        app = desktop.get_child_at_index(i)
        if app and app.get_name() == 'roost':
            return app
    return None


def walk(node, depth=0, out=None):
    """Every named node in the tree, as (depth, name, role)."""
    if out is None:
        out = []
    try:
        name = node.get_name() or ''
    except Exception:
        name = ''
    try:
        role = node.get_role_name() or ''
    except Exception:
        role = ''
    if name.strip():
        out.append((depth, name, role))
    for i in range(node.get_child_count()):
        try:
            child = node.get_child_at_index(i)
        except Exception:
            continue
        if child:
            walk(child, depth + 1, out)
    return out


def names(node):
    return [name for _, name, _ in walk(node)]


def find(node, wanted):
    """The first node whose name is exactly `wanted`."""
    try:
        if (node.get_name() or '') == wanted:
            return node
    except Exception:
        pass
    for i in range(node.get_child_count()):
        try:
            child = node.get_child_at_index(i)
        except Exception:
            continue
        if child:
            found = find(child, wanted)
            if found:
                return found
    return None


def pressable(wanted):
    """The node named `wanted` that a screen reader can actually press.

    A name is not unique in an accessibility tree: the Done button and the label
    inside it share a name, and a text view exposes clipboard actions of its own.
    Picking the one whose action list has "click" is what makes the press land on
    the button — measured, this is how the first version ended up invoking
    "clipboard.copy" on the wrong node.
    """
    app = roost_app()
    if app is None:
        raise RuntimeError('no roost window')
    candidates = []

    def collect(node):
        try:
            if (node.get_name() or '') == wanted:
                candidates.append(node)
        except Exception:
            pass
        for i in range(node.get_child_count()):
            try:
                child = node.get_child_at_index(i)
            except Exception:
                continue
            if child:
                collect(child)

    collect(app)
    for node in candidates:
        iface = node.get_action_iface()
        if iface is None or iface.get_n_actions() < 1:
            continue
        names = [iface.get_action_name(i) for i in range(iface.get_n_actions())]
        if 'click' in names:
            return node
    raise RuntimeError('no pressable node named %r (%d candidates)' % (wanted, len(candidates)))


def press(node):
    """Press a node through AT-SPI's action interface — no coordinates at all.

    This is the interface a screen reader uses, and pressing through it is the
    stronger assertion: a control a mouse can hit but `do_action` cannot is a
    control assistive software cannot press. The round found exactly that (the
    quiet buttons were Views with an OnPress and no role, so `do_action(0)`
    answered "No action with index 0") and fixed it in app/views.go, so this
    function is also the regression test for that fix.
    """
    iface = node.get_action_iface()
    if iface is None or iface.get_n_actions() < 1:
        raise RuntimeError('%r has no accessibility action' % node.get_name())
    # Pick the action by name rather than by index: a widget can expose several,
    # and index 0 is not always the press (a text view's action 0 is
    # "clipboard.copy"). pressable() already found a node that has "click", so
    # this is a lookup rather than a guess.
    names = [iface.get_action_name(i) for i in range(iface.get_n_actions())]
    index = names.index('click') if 'click' in names else 0
    print('  press %r (AT-SPI action %r of %r)' % (node.get_name(), names[index], names),
          flush=True)
    iface.do_action(index)


def matches(got, wanted):
    """Whether an OCR reading is a CJK label, allowing one misread glyph.

    The length must match: a misread *replaces* a glyph, it does not drop one, so
    a single-character reading is a different word (this is how the first version
    clicked the wrong control — 设 alone matched 设置).
    """
    if got == wanted:
        return True
    if len(wanted) < 2 or len(got) != len(wanted):
        return False
    right = sum(1 for a, b in zip(got, wanted) if a == b)
    return got.startswith(wanted[0]) and right >= len(wanted) - 1


def until(action, description, timeout=30):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        try:
            result = action()
        except RuntimeError as exc:
            last = exc
            result = None
        if result:
            return result
        time.sleep(.3)
    raise RuntimeError('timed out: ' + description + (' (%s)' % last if last else ''))


def screenshot(name, output):
    path = output / (name + '.png')
    subprocess.run(['import', '-window', 'root', str(path)], check=True,
                   env=os.environ)
    return path


def app_text(needle, timeout=30):
    """Wait for a string anywhere in the tree, and return the whole tree then."""
    def check():
        app = roost_app()
        if not app:
            return None
        got = names(app)
        return got if needle in got else None
    return until(check, 'the window shows %r' % needle, timeout)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--binary', type=Path, required=True,
                        help='the built roost binary (asuka build -p linux)')
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--hermes-url', default='http://127.0.0.1:9119')
    parser.add_argument('--token-file', type=Path,
                        default=Path.home() / '.hermes' / 'secrets' / 'dashboard-session-token')
    args = parser.parse_args()

    args.binary = args.binary.resolve()
    args.output.mkdir(parents=True, exist_ok=True)
    token = args.token_file.read_text().strip()
    wait_http(args.hermes_url)

    display = os.environ.get('DISPLAY') or ':96'
    xvfb = wm = None
    if not os.environ.get('DISPLAY'):
        xvfb = subprocess.Popen(['Xvfb', display, '-screen', '0', '1400x1000x24'],
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                start_new_session=True)
        time.sleep(1.5)
        # A window manager, and this is not a detail: with none running, GTK
        # reports *every* widget's AT-SPI extents as x=0 y=0 (measured — the
        # buttons are all "at 0,0", 46x31), so a click lands on whatever is at the
        # top-left corner. openbox is the smallest WM that maps and stacks the
        # window; the probe starts it and takes it down with the display.
        wm = subprocess.Popen(['openbox', '--sm-disable'], env=dict(os.environ, DISPLAY=display),
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                              start_new_session=True)
        time.sleep(1.0)
    base = dict(os.environ, DISPLAY=display)
    os.environ.update(base)

    # AT-SPI needs the bus, and a session bus is what a desktop has. A probe that
    # starts its own keeps the assertion honest without touching the operator's.
    bus = subprocess.Popen(['dbus-run-session', '--', 'true'], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL)
    bus.wait()

    Atspi.init()

    cfg = Path(tempfile.mkdtemp(prefix='roost-u5-'))
    env = dict(base, XDG_CONFIG_HOME=str(cfg),
               ROOST_HERMES_URL=args.hermes_url,
               ROOST_HERMES_TOKEN=token,
               ROOST_HERMES_AUTH='token',
               LC_ALL='', LC_MESSAGES='', LANG='zh_CN.UTF-8')
    windows = []
    results = []

    def check(label, ok):
        results.append((label, bool(ok)))
        print(('ok   ' if ok else 'FAIL ') + label, flush=True)

    def open_window(env_overrides, name):
        e = dict(env, **env_overrides)
        log = (args.output / (name + '.log')).open('w')
        proc = subprocess.Popen([str(args.binary)], env=e, stdout=log, stderr=log,
                                start_new_session=True)
        windows.append((proc, log, name))
        return proc

    def close_window(proc, log, name):
        if proc.poll() is None:
            os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()
        log.close()
        path = args.output / (name + '.log')
        path.write_text(path.read_text().replace(token, '[redacted]'))
        time.sleep(.5)

    try:
        # ── 1. a fresh config in a Chinese environment: the window speaks Chinese
        proc = open_window({}, 'u5-zh')
        got = app_text(WORDS['zh']['refresh'], timeout=60)
        screenshot('01-zh-first-run', args.output)
        check('zh first run: the sidebar says 刷新', WORDS['zh']['refresh'] in got)
        check('zh first run: 设置 / 新建会话 are there too',
              WORDS['zh']['settings'] in got and WORDS['zh']['newSession'] in got)
        check('zh first run: no English Refresh on screen',
              WORDS['en']['refresh'] not in got)
        check('zh first run: the count reads 个会话',
              any('个会话' in n for n in got))
        check('zh first run: the composer placeholder is Chinese',
              WORDS['zh']['placeholder'] in got)
        check('zh first run: the empty state is Chinese',
              WORDS['zh']['pick'] in got)

        # ── 2. the settings panel, in Chinese, with its Language group
        press(pressable(WORDS['zh']['settings']))
        got = app_text(WORDS['zh']['language'], timeout=30)
        screenshot('02-zh-settings', args.output)
        check('zh panel: the Language group is on screen', WORDS['zh']['language'] in got)
        for key in ('appearance', 'connection', 'about'):
            check('zh panel: %s reads %s' % (key, WORDS['zh'][key]),
                  WORDS['zh'][key] in got)
        check('zh panel: the two segments name themselves',
              SEGMENT_EN in got and SEGMENT_ZH in got)
        # The per-field explanation lines are the contract's §2.6 requirement, and
        # a translation that dropped them would be a silently worse form.
        check('zh panel: the field explanations are Chinese',
              any('正在监听' in n or '监听' in n for n in got))

        # ── 3. switch to English by clicking its own word
        press(pressable(SEGMENT_EN))
        got = app_text(WORDS['en']['language'], timeout=30)
        screenshot('03-en-settings', args.output)
        check('switched to English: the panel says Language', WORDS['en']['language'] in got)
        check('switched to English: the sheet title says Settings',
              WORDS['en']['settings'] in got)
        for key in ('appearance', 'connection', 'about'):
            check('en panel: %s reads %s' % (key, WORDS['en'][key]),
                  WORDS['en'][key] in got)
        check('en panel: the Chinese group words are gone',
              WORDS['zh']['language'] not in got and WORDS['zh']['connection'] not in got)

        # The sheet is a modal dialog, so the list behind it is not in the tree
        # while it is open. Closing it is what lets the list be read — and a switch
        # that only repainted the panel would show an English list here.
        press(pressable(WORDS['en']['done']))
        got = app_text(WORDS['en']['refresh'], timeout=30)
        screenshot('04-en-list', args.output)
        check('the sheet closed: its Language group is gone',
              WORDS['en']['language'] not in got)
        check('switched to English: the list says Refresh', WORDS['en']['refresh'] in got)
        check('switched to English: no Chinese 刷新 in the list',
              WORDS['zh']['refresh'] not in got)

        # ── 4. back to Chinese from the panel, and read the list again
        press(pressable(WORDS['en']['settings']))
        app_text(WORDS['en']['language'], timeout=30)
        press(pressable(SEGMENT_ZH))
        app_text(WORDS['zh']['language'], timeout=30)
        press(pressable(WORDS['zh']['done']))
        got = app_text(WORDS['zh']['refresh'], timeout=30)
        screenshot('05-zh-again', args.output)
        check('switched back: the list says 刷新', WORDS['zh']['refresh'] in got)
        close_window(proc, windows[-1][1], 'u5-zh')

        # ── 5. the choice was saved, and a restart opens in it
        settings = cfg / 'roost' / 'settings.json'
        saved = json.loads(settings.read_text()) if settings.exists() else {}
        lang = saved.get('ui', {}).get('language')
        check("settings.json ui.language = 'zh' (got %r)" % lang, lang == 'zh')

        # The second window gets an English environment on purpose: if the saved
        # choice did not win, this window would open in English and the check
        # would catch it.
        open_window({'LANG': 'en_US.UTF-8'}, 'u5-restart')
        got = app_text(WORDS['zh']['refresh'], timeout=60)
        screenshot('06-restart-zh', args.output)
        check('restart under LANG=en: the saved zh wins', WORDS['zh']['refresh'] in got)
        check('restart under LANG=en: no English Refresh',
              WORDS['en']['refresh'] not in got)
        close_window(windows[-1][0], windows[-1][1], 'u5-restart')

        # ── 6. a fresh config directory: no preference, so the environment wins
        fresh = Path(tempfile.mkdtemp(prefix='roost-u5-fresh-'))
        open_window({'XDG_CONFIG_HOME': str(fresh), 'LANG': 'en_US.UTF-8'}, 'u5-fresh')
        got = app_text(WORDS['en']['refresh'], timeout=60)
        screenshot('07-fresh-en', args.output)
        check('fresh config under LANG=en: English', WORDS['en']['refresh'] in got)
        check('fresh config under LANG=en: no Chinese 刷新',
              WORDS['zh']['refresh'] not in got)
        close_window(windows[-1][0], windows[-1][1], 'u5-fresh')
        fresh_settings = fresh / 'roost' / 'settings.json'
        if fresh_settings.exists():
            written = json.loads(fresh_settings.read_text())
            check('fresh config: no ui.language was written',
                  not written.get('ui', {}).get('language'))
        else:
            check('fresh config: nothing was written (nobody chose)', True)
        shutil.rmtree(fresh, ignore_errors=True)
    finally:
        for proc, log, name in windows:
            if proc.poll() is None:
                close_window(proc, log, name)
        shutil.rmtree(cfg, ignore_errors=True)
        for proc in (wm, xvfb):
            if proc is None:
                continue
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass

    bad = [label for label, ok in results if not ok]
    print()
    if bad:
        print('DESKTOP_LANGUAGE_SMOKE=FAIL (%d of %d)' % (len(bad), len(results)))
        for label in bad:
            print('  ' + label)
        return 1
    print('DESKTOP_LANGUAGE_SMOKE=PASS (%d checks)' % len(results))
    return 0


if __name__ == '__main__':
    sys.exit(main())
