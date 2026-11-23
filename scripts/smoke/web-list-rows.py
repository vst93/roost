#!/usr/bin/env python3
"""web-list-rows.py — does every row of the hub's list reach the browser?

Why this exists (docs/M185-A7.md §8, docs/M232-A3.md): asuka v0.2.12's wasm
backend reads the wrong element of a **list of structs** — row 0 is right, row 1
comes out as the previous element's tail, row 2 is right again. roost's session
list is exactly that shape (`json.decode<SessionPage>` then `for s in rows`), so
on a v0.2.12 bundle every second session reads as blank, the window's own guard
(`app/app.asuka:102`) rejects the page, and the browser says the hub returned an
invalid list about a hub that answered 200 with good rows.

`scripts/smoke/asuka-wasm-json.py` pins the compiler defect with a 30-line app.
This probe pins the **acceptance criterion** instead: a real hub, a real
`hermes serve`, a real Chromium, and the question "are all N titles on screen?".
It takes a prebuilt bundle (`--web-dir`) so the same run can be pointed at any
CLI's output without rebuilding — the full app's web build is ~25 minutes here,
because asuka emits one 5.6 MB C file and Zig needs ~10 of those minutes for it
alone.

What it asserts:

  LIST_ROWS_ALL_ON_SCREEN   every title the hub's JSON carries is in the page's
                            own text, and the page's own count says the same N.
                            A v0.2.12 bundle stops at the guard: no list at all.
  LIST_ROWS_CONTROL         the hub really has the rows (read from its JSON, not
                            from the page) — otherwise "all on screen" is a
                            statement about an empty list.

Usage:
  python3 scripts/smoke/web-list-rows.py --web-dir /tmp/build-v0212/web
  python3 scripts/smoke/web-list-rows.py --web-dir /tmp/build-v0210/web   # control

Needs: a `hermes serve` on --hermes-url, playwright's chromium, `go build`.
Exit 0 only when every title is on screen. Exit 2 when a tool is missing.
"""
import argparse
import json
import mimetypes
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import tempfile
import threading
import urllib.request
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer

repo = Path(__file__).resolve().parents[2]


def free_port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]


def wait_port(port, seconds=40):
    import time
    deadline = time.time() + seconds
    while time.time() < deadline:
        try:
            with socket.create_connection(('127.0.0.1', port), timeout=0.5):
                return True
        except OSError:
            time.sleep(0.15)
    return False


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--web-dir', required=True, help='a built web bundle (has index.html)')
    ap.add_argument('--hermes-url', default=os.environ.get('ROOST_HERMES_URL', 'http://127.0.0.1:9119'))
    ap.add_argument('--hermes-token-file', default=str(
        Path.home() / '.hermes/secrets/dashboard-session-token'))
    ap.add_argument('--timeout', type=int, default=120)
    args = ap.parse_args()

    web = Path(args.web_dir)
    if not (web / 'index.html').exists():
        print('WEB_LIST_ROWS=INCONCLUSIVE  no index.html in ' + str(web))
        return 2
    try:
        from playwright.sync_api import sync_playwright
    except ImportError:
        print('WEB_LIST_ROWS=INCONCLUSIVE  no playwright (npm install playwright)')
        return 2

    token = 'rows-' + str(os.getpid())
    hub_port, web_port = free_port(), free_port()
    origin = 'http://127.0.0.1:{0}'.format(web_port)
    out = Path(tempfile.mkdtemp(prefix='roost-list-rows-'))
    procs = []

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

    def stop_all():
        for p in procs:
            try:
                p.terminate()
                p.wait(timeout=8)
            except Exception:
                try:
                    p.kill()
                except Exception:
                    pass

    try:
        roostd = out / 'roostd'
        build = subprocess.run(['go', 'build', '-o', str(roostd), './cmd/roostd'],
                               cwd=str(repo), capture_output=True, text=True)
        if build.returncode != 0:
            print('WEB_LIST_ROWS=INCONCLUSIVE  go build roostd failed: ' + build.stderr[-300:])
            return 2

        cfg = out / 'config'
        (cfg / 'roost').mkdir(parents=True, exist_ok=True)
        (cfg / 'roost/token').write_text(token + '\n')
        hub_args = [str(roostd), 'serve', '--agent', 'hermes',
                    '--listen', '127.0.0.1:{0}'.format(hub_port), '--token', token,
                    '--hermes-url', args.hermes_url,
                    '--allow-origin', origin]
        tokfile = Path(args.hermes_token_file)
        if tokfile.exists():
            hub_args += ['--hermes-token', tokfile.read_text().strip()]
        logf = (out / 'hub.log').open('w')
        procs.append(subprocess.Popen(hub_args, cwd=str(repo), stdout=logf, stderr=logf,
                                      env=dict(os.environ, XDG_CONFIG_HOME=str(cfg)),
                                      start_new_session=True))
        if not wait_port(hub_port):
            print('WEB_LIST_ROWS=FAIL  the hub did not start: ' +
                  (out / 'hub.log').read_text()[-400:])
            return 1

        req = urllib.request.Request(
            'http://127.0.0.1:{0}/api/v1/sessions?limit=0'.format(hub_port),
            headers={'Authorization': 'Bearer ' + token})
        with urllib.request.urlopen(req, timeout=30) as response:
            page = json.load(response)
        sessions = page['sessions']
        if page['count'] != len(sessions) or page['count'] < 2:
            print('LIST_ROWS_CONTROL=FAIL  the hub carries {0} rows, a list-of-structs '
                  'defect needs at least 2'.format(page['count']))
            return 1
        print('LIST_ROWS_CONTROL=PASS  the hub answered {0} sessions (its own JSON)'
              .format(page['count']), flush=True)

        with sync_playwright() as pw:
            browser = pw.chromium.launch(args=['--no-sandbox'])
            ctx = browser.new_context(viewport={'width': 1100, 'height': 900})
            p = ctx.new_page()
            p.goto(origin + '/', wait_until='load', timeout=60000)
            p.wait_for_timeout(2500)
            # Asuka draws a pressable as a div with role=button, not a <button>
            # (the web host's own DOM), so the label is what picks the press.
            # The inputs are picked by what they are, not by position: the first
            # one on this screen is the *local* Hermes search field, and filling
            # it left the hub form empty (measured — the page stayed at "Offline
            # · no sessions loaded").
            fields = p.locator('input.asuka-field')
            url_field = p.locator('input.asuka-field[placeholder="https://hub.example.com"]')
            token_field = p.locator('input.asuka-field[type="password"]')
            url_field.fill('http://127.0.0.1:{0}'.format(hub_port))
            token_field.fill(token)
            p.locator('.asuka-pressable', has_text=re.compile(r'^(Connect / Refresh|连接 / 刷新)$')).first.click()
            text = ''
            deadline = __import__('time').time() + args.timeout
            while __import__('time').time() < deadline:
                text = p.evaluate('document.body.innerText')
                if re.search(r'\d+ (?:sessions|个会话)', text):
                    break
                p.wait_for_timeout(300)
            text = p.evaluate('document.body.innerText')
            p.screenshot(path=str(out / 'list.png'), full_page=True)
            browser.close()

        m = re.search(r'(\d+) (?:sessions|个会话)', text)
        if not m:
            print('LIST_ROWS_ALL_ON_SCREEN=FAIL  the page never drew a count; it said: '
                  + ' '.join(text.split())[-300:])
            return 1
        drawn = int(m.group(1))
        if drawn != page['count']:
            print('LIST_ROWS_ALL_ON_SCREEN=FAIL  page says {0}, the hub carries {1}'
                  .format(drawn, page['count']))
            return 1
        # The rows the hub's own JSON names must be the rows on screen. A blank
        # second row shows up here even when the count line is right.
        titles = [s['title'] for s in sessions if s.get('title')]
        missing = [t for t in titles if t not in text]
        if missing:
            print('LIST_ROWS_ALL_ON_SCREEN=FAIL  {0} of {1} titles missing, first: {2}'
                  .format(len(missing), len(titles), missing[:2]))
            return 1
        print('LIST_ROWS_ALL_ON_SCREEN=PASS  {0} sessions, all {1} titles on screen'
              .format(drawn, len(titles)))
        print('WEB_LIST_ROWS=PASS  ' + str(web))
        return 0
    finally:
        stop_all()
        site.shutdown()


if __name__ == '__main__':
    sys.exit(main())
