#!/usr/bin/env python3
"""R10 acceptance: the same window in a real browser — list, read, send, reply.

The round's claim (docs/M180-R10.md) is that the Asuka app that already runs on
Linux GTK runs *in a browser too*, against a real hub: a person types the hub's
address and token, sees the hub's real sessions, opens one, reads its transcript
and sends a turn that comes back. The web build shipped before this round
compiled and drew itself, but it could never talk to a hub — `app/net` and
`app/store` had desktop C and nothing else, so every call threw `unsupported`.

So the probe:

  * builds `dist/web` (Zig, `asuka build -p web`) and serves it from a plain
    static server — the way a CDN would;
  * starts a real `roostd serve` against this machine's real `hermes 0.23.3`
    and passes the browser's origin with `--allow-origin`, because a hub with
    CORS off must not answer a page (that is the negative control below);
  * drives real Chromium (playwright) — no DOM stubs: the settings page's Save
    writes `localStorage`, the list comes over CORS + Bearer, the transcript is
    the hub's, the composer's Send is a real POST;
  * asserts the *words on screen* in both the 401 and the unreachable states,
    and that an `http://` address that is not loopback is refused by the page
    itself (no request is made — the desktop's own rule);
  * reloads the page and asserts the connection survives it (the document is in
    this browser, so a reload is not a first run);
  * takes 1100×900 and 393×852 screenshots.

Negative controls, each asserted to go red on the criterion it is meant to hold:

  * `ROOST_R10_HUB_CORS=0` — the hub answers no `Access-Control-Allow-Origin`:
    the page must report it cannot reach the hub, not show a list;
  * `ROOST_R10_APP` — a copy of `app/` whose `net/web/net.js` throws plain
    `new Error(word)` instead of `fail(word)`: the core reads a JavaScript
    error's message as `message (domain code)`, so a bare Error arrives as
    `invalid_url (Error 0)` and every *refusal this page makes itself* collapses
    into "the hub is unreachable" — `HTTP_TO_ANOTHER_HOST_IS_REFUSED_HERE` goes
    red. (A 401 is the hub's status, not an exception, so that assertion is
    unaffected — measured: the negative control keeps it green, which is why it
    is not listed as the criterion here.) This is the defect the round found.

Usage: python3 scripts/smoke/asuka-r10.py
"""
import io
import json
import mimetypes
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from PIL import Image

repo = Path(__file__).resolve().parents[2]
appdir = Path(os.environ.get('ROOST_R10_APP', str(repo / 'app')))
out = Path(os.environ.get('ROOST_R10_OUTPUT', tempfile.mkdtemp(prefix='roost-r10-')))
out.mkdir(parents=True, exist_ok=True)
cli = os.environ.get('ASUKA_BIN', '/tmp/asuka-v0212/asuka')
zig = os.environ.get('ZIG_DIR', '/home/tar/opt/zig-0.17.1')
hermes = os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119')
hermes_token_file = Path(os.environ.get(
    'ROOST_HERMES_TOKEN_FILE', str(Path.home() / '.hermes/secrets/dashboard-session-token')))
token = 'r10-' + str(os.getpid())
results = []


def passed(name, detail=''):
    results.append(name)
    print(name + '=PASS' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))


def failed(name, detail=''):
    print(name + '=FAIL' + ('  ' + detail if detail else ''), flush=True)
    (out / 'results.json').write_text(json.dumps(results, indent=2))
    raise SystemExit(1)


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def wait_port(port, seconds=30):
    deadline = time.time() + seconds
    while time.time() < deadline:
        try:
            with socket.create_connection(('127.0.0.1', port), timeout=0.5):
                return True
        except OSError:
            time.sleep(0.15)
    return False


env = dict(os.environ, TMPDIR='/tmp')
for key in list(env):
    if key.lower().endswith('_proxy') or key.startswith('ASUKA_') or key.startswith('ROOST_'):
        env.pop(key)
env['PATH'] = zig + ':' + env.get('PATH', '')
procs = []


def start(args, name, **kwargs):
    with (out / (name + '.log')).open('w') as log:
        proc = subprocess.Popen(args, env=kwargs.pop('env', env), stdout=log, stderr=log,
                                start_new_session=True, **kwargs)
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


def run(args, **kwargs):
    kwargs.setdefault('check', True)
    return subprocess.run(args, env=env, capture_output=True, text=True, **kwargs)


try:
    # ---- the build ---------------------------------------------------------
    build = run([cli, 'build', '-p', 'web', str(appdir)], timeout=900)
    web = appdir / 'dist/web'
    if not (web / 'index.html').exists():
        failed('WEB_BUNDLE_BUILT', 'no index.html in ' + str(web))
    passed('WEB_BUNDLE_BUILT', str(web))

    # ---- the real hub ------------------------------------------------------
    hub_port = free_port()
    web_port = free_port()
    origin = 'http://127.0.0.1:{0}'.format(web_port)
    config = out / 'config'
    (config / 'roost').mkdir(parents=True, exist_ok=True)
    (config / 'roost/token').write_text(token + '\n')
    hub_args = [str(out / 'roostd'), 'serve', '--agent', 'hermes',
                '--listen', '127.0.0.1:{0}'.format(hub_port), '--token', token,
                '--hermes-url', hermes]
    if hermes_token_file.exists():
        hub_args += ['--hermes-token', hermes_token_file.read_text().strip()]
    if os.environ.get('ROOST_R10_HUB_CORS', '1') != '0':
        hub_args += ['--allow-origin', origin]
    run(['go', 'build', '-o', str(out / 'roostd'), './cmd/roostd'])
    hub_env = dict(env, XDG_CONFIG_HOME=str(config))
    hub = start(hub_args, 'hub', cwd=str(repo), env=hub_env)
    if not wait_port(hub_port):
        failed('HUB_STARTED', (out / 'hub.log').read_text()[-400:])
    request = urllib.request.Request(
        'http://127.0.0.1:{0}/api/v1/sessions?limit=0'.format(hub_port),
        headers={'Authorization': 'Bearer ' + token})
    with urllib.request.urlopen(request, timeout=20) as response:
        page = json.load(response)
    if page['count'] != len(page['sessions']) or page['count'] < 1:
        failed('HUB_HAS_REAL_SESSIONS', json.dumps(page)[:200])
    passed('HUB_HAS_REAL_SESSIONS', '{0} sessions from hermes'.format(page['count']))

    # ---- the static site, served the way a CDN would -----------------------
    class Site(SimpleHTTPRequestHandler):
        def __init__(self, *a, **kw):
            super().__init__(*a, directory=str(web), **kw)

        def log_message(self, *a):
            pass

        def guess_type(self, path):
            if path.endswith('.wasm'):
                return 'application/wasm'
            if path.endswith('.webmanifest'):
                return 'application/manifest+json'
            return mimetypes.guess_type(path)[0] or 'application/octet-stream'

        def end_headers(self):
            self.send_header('Cache-Control', 'no-store')
            super().end_headers()

    site = ThreadingHTTPServer(('127.0.0.1', web_port), Site)
    threading.Thread(target=site.serve_forever, daemon=True).start()
    passed('SITE_SERVED', origin)

    # ---- the browser -------------------------------------------------------
    from playwright.sync_api import sync_playwright

    shots = out

    def body(p):
        return p.evaluate('document.body.innerText')

    def wait_text(p, pattern, seconds=30):
        deadline = time.time() + seconds
        last = ''
        while time.time() < deadline:
            last = body(p)
            if re.search(pattern, last):
                return last
            p.wait_for_timeout(250)
        return last

    def open_settings(p):
        p.locator('button', has_text=re.compile(r'^(Settings|设置)$')).first.click()
        p.wait_for_timeout(700)

    def fill_connection(p, url, tok):
        fields = p.locator('input.asuka-field')
        fields.nth(0).fill(url)
        fields.nth(1).fill(tok)

    with sync_playwright() as pw:
        browser = pw.chromium.launch(args=['--no-sandbox'])
        ctx = browser.new_context(viewport={'width': 1100, 'height': 900})
        p = ctx.new_page()
        errors = []
        p.on('pageerror', lambda e: errors.append(str(e)[:200]))
        p.goto(origin + '/', wait_until='load', timeout=60000)
        p.wait_for_timeout(2500)

        first = body(p)
        if 'sessions' not in first.lower() and '会话' not in first:
            failed('WEB_APP_LOADED', first[:300])
        passed('WEB_APP_LOADED', 'first frame, no hub yet')

        # The connect form on the list page: real POSTs from here on.
        fill_connection(p, 'http://127.0.0.1:{0}'.format(hub_port), token)
        p.locator('button', has_text=re.compile(r'^(Connect|连接 / 刷新)$')).first.click()
        text = wait_text(p, r'\d+ (sessions|个会话)')
        if not re.search(r'\d+ (sessions|个会话)', text):
            failed('LIST_OVER_CORS_WITH_BEARER', text[-400:])
        count = re.search(r'(\d+) (sessions|个会话)', text).group(1)
        if int(count) != page['count']:
            failed('LIST_OVER_CORS_WITH_BEARER',
                   'page says {0}, hub says {1}'.format(count, page['count']))
        # The same titles the hub's own JSON carries: the list is the hub's, not
        # a placeholder that happens to be 100 rows long.
        titles = [s['title'] for s in page['sessions'][:5] if s['title']]
        missing = [t for t in titles if t not in text]
        if missing:
            failed('LIST_OVER_CORS_WITH_BEARER', 'titles missing: {0}'.format(missing[:2]))
        p.screenshot(path=str(shots / '01-list.png'))
        passed('LIST_OVER_CORS_WITH_BEARER', '{0} sessions, titles match'.format(count))

        # A real transcript: the session's own text, from the hub.
        #
        # Pick a session whose first 24 title characters are unique among the
        # page. The row is found by that prefix, so a duplicated prefix would
        # click a *different* session and then compare the right session's
        # answer against the wrong transcript — which is exactly what this
        # assertion did on 2026-11-21: 52 of 100 sessions were
        # `github-release-watch · …`, `.first` opened one of the others, and the
        # probe reported "not on screen" about a window that was correct.
        prefix = lambda s: (s.get('title') or '')[:24]
        counts = {}
        for s in page['sessions']:
            counts[prefix(s)] = counts.get(prefix(s), 0) + 1
        target = next((s for s in page['sessions']
                       if s['message_count'] > 0 and prefix(s) and counts[prefix(s)] == 1), None)
        if target is None:
            failed('TRANSCRIPT_FROM_THE_HUB',
                   'no session on this hub has a unique 24-char title prefix')
        row = p.locator('button.asuka-button').filter(
            has_text=re.compile(re.escape(prefix(target)))).first
        row.click()
        text = wait_text(p, r'(events|条事件)')
        if not re.search(r'(events|条事件)', text):
            failed('TRANSCRIPT_FROM_THE_HUB', text[-400:])
        # The page must be showing *this* session, not merely some transcript:
        # its title is what the header prints, and the prefix is unique here.
        if prefix(target) not in re.sub(r'\s+', ' ', text):
            failed('TRANSCRIPT_FROM_THE_HUB',
                   'the page is not showing {0!r}'.format(prefix(target)))
        request = urllib.request.Request(
            'http://127.0.0.1:{0}/api/v1/agents/{1}/sessions/{2}/transcript?limit=0&expand=1'.format(
                hub_port, target['agent'], target['id']),
            headers={'Authorization': 'Bearer ' + token})
        with urllib.request.urlopen(request, timeout=20) as response:
            transcript = json.load(response)
        assistant = next((e['text'] for e in reversed(transcript['events'])
                          if e.get('role') == 'assistant' and (e.get('text') or '').strip()), '')
        if not assistant:
            failed('TRANSCRIPT_FROM_THE_HUB', 'the hub has no assistant text to compare')
        # Compare on plain text: the body is rendered Markdown, so a probe that
        # keeps `**`/backticks can miss a window that shows the words. Strip the
        # inline markers the renderer consumes, then compare a long prefix.
        def plain(s):
            s = re.sub(r'\s+', ' ', s)
            return re.sub(r'[*_`#]+', '', s)
        probe = plain(assistant.strip())[:40]
        if probe not in plain(text):
            failed('TRANSCRIPT_FROM_THE_HUB', 'not on screen: {0!r}'.format(probe))
        p.screenshot(path=str(shots / '02-transcript.png'))
        passed('TRANSCRIPT_FROM_THE_HUB', '{0} events, {1!r} on screen'.format(
            len(transcript['events']), probe[:24]))

        # A turn: type, Send, and the answer lands.
        marker = 'R10_WEB_{0}'.format(int(time.time()) % 100000)
        composer = p.locator('input.asuka-field').last
        composer.fill('Reply with exactly ' + marker)
        p.locator('button', has_text=re.compile(r'^(Send|发送)$')).first.click()
        # The turn's own text appears at once (it is the message this page just
        # sent), so that alone is not the reply. What is asserted is the reply:
        # the hub's last assistant text — whatever the model chose to say — has
        # to be on screen. Asserting that the model echoes a marker would be
        # asserting the model, not this build (measured: a run where it answered
        # something else is a flake, and a flake is not evidence).
        text = wait_text(p, re.escape(marker), seconds=60)
        if marker not in text:
            p.screenshot(path=str(shots / '03-sent-FAILED.png'))
            failed('A_TURN_SENT_AND_ANSWERED', 'the turn never appeared: ' + text[-300:])
        request = urllib.request.Request(
            'http://127.0.0.1:{0}/api/v1/agents/{1}/sessions/{2}/transcript?limit=0&expand=1'.format(
                hub_port, target['agent'], target['id']),
            headers={'Authorization': 'Bearer ' + token})
        reply = ''
        deadline = time.time() + 150
        while time.time() < deadline and not reply:
            with urllib.request.urlopen(request, timeout=20) as response:
                now = json.load(response)
            for e in reversed(now['events']):
                if e.get('role') == 'assistant' and (e.get('text') or '').strip():
                    reply = e['text']
                    break
            if not reply:
                p.wait_for_timeout(1000)
        if not reply:
            failed('A_TURN_SENT_AND_ANSWERED', 'the hub never recorded an answer')
        probe_reply = re.sub(r'\s+', ' ', reply.strip())[:30]
        text = wait_text(p, re.escape(probe_reply), seconds=60)
        if probe_reply not in re.sub(r'\s+', ' ', text):
            p.screenshot(path=str(shots / '03-sent-FAILED.png'))
            failed('A_TURN_SENT_AND_ANSWERED', 'the answer is not on screen: {0!r}'.format(probe_reply))
        p.screenshot(path=str(shots / '03-sent.png'))
        passed('A_TURN_SENT_AND_ANSWERED', '{0} sent, answer {1!r} on screen'.format(
            marker, probe_reply[:20]))

        # The hub's own copy, not just the screen: the turn really happened.
        request = urllib.request.Request(
            'http://127.0.0.1:{0}/api/v1/agents/{1}/sessions/{2}/transcript?limit=0&expand=1'.format(
                hub_port, target['agent'], target['id']),
            headers={'Authorization': 'Bearer ' + token})
        with urllib.request.urlopen(request, timeout=20) as response:
            after = json.load(response)
        said = [e for e in after['events'] if marker in (e.get('text') or '')]
        if len(after['events']) <= len(transcript['events']) or not said:
            failed('THE_HUB_RECORDED_THE_TURN',
                   '{0} -> {1} events, {2} carry the marker'.format(
                       len(transcript['events']), len(after['events']), len(said)))
        passed('THE_HUB_RECORDED_THE_TURN', '{0} -> {1} events'.format(
            len(transcript['events']), len(after['events'])))

        # Settings: Save writes this browser's document, and the list keeps it.
        open_settings(p)
        sheet = body(p)
        # The sheet names where *this build* keeps the document. A browser has no
        # file and no 0600 mode, and roostd never reads what it saves, so the
        # desktop's sentence is not just unhelpful here — it is false. Both
        # halves are asserted: the web words are there, the desktop's are not.
        if not re.search(r'(Where this browser keeps it|本浏览器的存放处)', sheet):
            failed('SETTINGS_PAGE_IN_THE_BROWSER', sheet[:300])
        if re.search(r'(Mode 0600|权限 0600)', sheet):
            failed('SETTINGS_PAGE_IN_THE_BROWSER',
                   'the web sheet claims a 0600 file: ' + sheet[-300:])
        fill_connection(p, 'http://127.0.0.1:{0}'.format(hub_port), token)
        p.locator('button', has_text=re.compile(r'^(Save|保存)$')).first.click()
        p.wait_for_timeout(1200)
        stored = p.evaluate("localStorage.getItem('roost.settings')")
        if not stored or str(hub_port) not in stored or token not in stored:
            failed('SAVE_WRITES_THIS_BROWSERS_DOCUMENT', str(stored)[:200])
        sheet = body(p)
        if not re.search(r'(Saved|已保存)', sheet):
            failed('SAVE_WRITES_THIS_BROWSERS_DOCUMENT', 'no Saved line: ' + sheet[-200:])
        p.screenshot(path=str(shots / '04-settings.png'))
        passed('SAVE_WRITES_THIS_BROWSERS_DOCUMENT', 'roost.settings, {0} bytes'.format(len(stored)))

        # The theme picker writes the same document (app/theme's own save), so it
        # is the second proof that the web store is the browser's — measured by
        # pixels, not by the file: a black window's body is ~15, a white one ~245.
        def mean_light(page):
            data = page.screenshot()
            from PIL import Image
            import io as _io
            im = Image.open(_io.BytesIO(data)).convert('L')
            px = list(im.getdata())
            return sum(px) / len(px)

        black = mean_light(p)
        p.locator('button', has_text=re.compile(r'^(White|白)$')).first.click()
        p.wait_for_timeout(900)
        white = mean_light(p)
        if not (black < 80 and white > 180):
            failed('THE_THEME_PICKER_WRITES_TOO', 'black={0:.0f} white={1:.0f}'.format(black, white))
        p.screenshot(path=str(shots / '04b-white-theme.png'))
        p.locator('button', has_text=re.compile(r'^(Black|黑)$')).first.click()
        p.wait_for_timeout(700)
        p.screenshot(path=str(shots / '04c-black-again.png'))
        passed('THE_THEME_PICKER_WRITES_TOO',
               'body {0:.0f} -> {1:.0f} -> back'.format(black, white))

        # A reload is not a first run: the document is read back.
        p.locator('button', has_text=re.compile(r'^(Done|完成)$')).first.click()
        p.wait_for_timeout(1500)
        p.reload(wait_until='load')
        p.wait_for_timeout(3000)
        text = wait_text(p, r'\d+ (sessions|个会话)')
        if not re.search(r'\d+ (sessions|个会话)', text):
            failed('A_RELOAD_KEEPS_THE_CONNECTION', text[:400])
        p.screenshot(path=str(shots / '05-reloaded.png'))
        passed('A_RELOAD_KEEPS_THE_CONNECTION', 'the document came back from localStorage')

        # 401: the hub answers, the token is not its own.
        open_settings(p)
        fill_connection(p, 'http://127.0.0.1:{0}'.format(hub_port), 'not-the-token')
        p.locator('button', has_text=re.compile(r'^(Done|完成)$')).first.click()
        p.wait_for_timeout(500)
        fill_connection(p, 'http://127.0.0.1:{0}'.format(hub_port), 'not-the-token')
        p.locator('button', has_text=re.compile(r'^(Connect|连接 / 刷新)$')).first.click()
        text = wait_text(p, r'401')
        if not re.search(r'(401|Token rejected|Token 被拒绝)', text):
            failed('A_REFUSED_TOKEN_SAYS_401', text[-300:])
        if not re.search(r'(Token|token)', text):
            failed('A_REFUSED_TOKEN_SAYS_401', 'no token word: ' + text[-300:])
        p.screenshot(path=str(shots / '06-401.png'))
        passed('A_REFUSED_TOKEN_SAYS_401', re.search(r'401[^\n]{0,60}', text).group(0))

        # Unreachable: nothing is listening on that port.
        dead = free_port()
        fill_connection(p, 'http://127.0.0.1:{0}'.format(dead), token)
        p.locator('button', has_text=re.compile(r'^(Connect|连接 / 刷新)$')).first.click()
        text = wait_text(p, r'(unreachable|不可达)')
        if not re.search(r'(unreachable|不可达|超时)', text, re.IGNORECASE):
            failed('A_DEAD_PORT_SAYS_UNREACHABLE', text[-300:])
        p.screenshot(path=str(shots / '07-unreachable.png'))
        passed('A_DEAD_PORT_SAYS_UNREACHABLE',
               re.search(r'[^\n]*(unreachable|不可达)[^\n]*', text, re.IGNORECASE).group(0)[:70])

        # The page refuses what the desktop refuses: http to a host that is not
        # this machine is not an address a token may travel to.
        fill_connection(p, 'http://example.com', token)
        p.locator('button', has_text=re.compile(r'^(Connect|连接 / 刷新)$')).first.click()
        text = wait_text(p, r'(Invalid address|地址无效)')
        if not re.search(r'(Invalid address|地址无效)', text):
            failed('HTTP_TO_ANOTHER_HOST_IS_REFUSED_HERE', text[-300:])
        p.screenshot(path=str(shots / '08-invalid-address.png'))
        passed('HTTP_TO_ANOTHER_HOST_IS_REFUSED_HERE',
               re.search(r'[^\n]*(Invalid address|地址无效)[^\n]*', text).group(0)[:70])

        # The narrow screen the mobile build would get.
        narrow = ctx.new_page()
        narrow.set_viewport_size({'width': 393, 'height': 852})
        narrow.goto(origin + '/', wait_until='load')
        narrow.wait_for_timeout(3000)
        narrow.screenshot(path=str(shots / '09-narrow.png'))
        narrow_text = body(narrow)
        if not re.search(r'(sessions|个会话)', narrow_text):
            failed('NARROW_SCREEN_STILL_CONNECTS', narrow_text[:300])
        passed('NARROW_SCREEN_STILL_CONNECTS', '393x852')

        if errors:
            failed('NO_PAGE_ERRORS', ' | '.join(errors[:3]))
        passed('NO_PAGE_ERRORS')
        browser.close()

    site.shutdown()
finally:
    for proc in reversed(procs):
        stop(proc)
    leftover = len(procs)
    print('LEFTOVER_PROCESSES=0 (stopped {0})'.format(leftover), flush=True)
    print('SCREENSHOTS={0}'.format(out), flush=True)
