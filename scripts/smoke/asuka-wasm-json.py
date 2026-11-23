#!/usr/bin/env python3
"""asuka-wasm-json.py — the web build's own answer to "read a list of structs".

Why this probe exists (docs/M184-A6.md §5): asuka **v0.2.12**'s wasm backend
mishandles a list of structs. The same source, the same Zig, the same browser:

    struct S { id: string }
    let rows = [S(id: "a"), S(id: "b"), S(id: "c"), S(id: "d")]
    for s in rows { out = out + s.id }        # "ab"   (v0.2.10: "abcd")
    for s in rows { if s.id.isEmpty() {...} } # 1 and 3 read as empty
    rows.map(r => r.id).joined(separator: ",") # "a,b" (v0.2.10: "a,b,c,d")

roost's session list is exactly that shape: `json.decode<SessionPage>(body)` then
`for s in rows { if s.id.isEmpty() { throw invalidData } }`. So on the web build
every second session reads as blank, the window's own guard rejects the page, and
the browser client says "the hub returned an invalid session list" about a hub
that answered 200 with 100 good rows (measured: scripts/smoke/asuka-r10.py goes
from PASS to FAIL on the same hub when only the CLI changes).

The native targets are unaffected: `asuka test` on the fake host, `asuka run`
(linux), and the GTK window all answer correctly, which is why this probe builds
a web bundle and reads it in real Chromium instead of using `asuka test`.

What it asserts, in one 30-line app — every one of them is a pattern roost's own
source uses (`grep` for it in app/):

  0. the three controls that say where a failure is (docs/M185-A7.md §8.3): a
     single struct's fields, a `[string]` list, and a list of structs whose
     fields are ints — a field read, a list, or only a *struct list*?
  1. for-in over a struct list, `s.field` concatenated  → app.asuka's title join
  2. for-in over a struct list, `s.field.isEmpty()`     → app.asuka's validity guard
  3. for-in over a struct list, `s.field` pushed        → transcript.asuka's folding
  4. `map` + `joined` over a struct list                → channelsOf / SessionList
  5. `filter` over a struct list                        → theme/tool folding
  6. index access `rows[i].field`                       → transcript rows
  7. `slice(from, to)` over a struct list               → live.asuka's frame trimming

Usage:
  python3 scripts/smoke/asuka-wasm-json.py                       # ASUKA_BIN or /tmp/asuka-v0212/asuka
  python3 scripts/smoke/asuka-wasm-json.py --cli /tmp/asuka-v0210/asuka
  python3 scripts/smoke/asuka-wasm-json.py --baseline /tmp/asuka-v0210/asuka
        # build with both and require the newer one to answer what the older does

Needs zig (ZIG_DIR or on PATH) and playwright's chromium. Exit 2 when a required
tool is missing or --pin-only cannot establish the installed version. Exit 0 only when every
line of the app's answer is the correct one.
"""
import argparse
import http.server
import mimetypes
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import threading

repo = Path(__file__).resolve().parents[2]

APP = '''struct Row { id: string; n: int }
struct Pair { a: int; b: int }

let rows = [Row(id: "a", n: 1), Row(id: "b", n: 2), Row(id: "c", n: 3), Row(id: "d", n: 4)]
let pairs = [Pair(a: 1, b: 2), Pair(a: 3, b: 4), Pair(a: 5, b: 6), Pair(a: 7, b: 8)]
let ids: [string] = ["p", "q", "r", "s"]

fn report() -> string {
  var out = ""
  // 0a. a single struct's fields: is a field read wrong by itself?
  let one = Row(id: "z", n: 9)
  out = out + "single={one.id}{one.n}"
  // 0b. a list of scalars: is every list wrong, or only structs'?
  var scalar = ""
  for s in ids { scalar = scalar + s }
  out = out + " scalar={scalar}"
  // 0c. a list of structs with no string field at all (ints only)
  var ints = ""
  for p in pairs { ints = ints + "{p.a}" }
  out = out + " intlist={ints}"
  // 1. for-in, field concatenated (app.asuka joins titles this way)
  var concat = ""
  for r in rows { concat = concat + r.id }
  out = out + " concat={concat}"
  // 2. for-in, field tested (app.asuka's "is this row readable" guard)
  var blanks = ""
  var i = 0
  for r in rows {
    if r.id.isEmpty() { blanks = blanks + "{i}," }
    i = i + 1
  }
  out = out + " blanks={blanks}"
  // 3. for-in, field pushed (transcript.asuka folds events into a list)
  var pushed: [string] = []
  for r in rows { pushed.push(r.id) }
  out = out + " pushed=" + pushed.joined(separator: "-")
  // 4. map + joined (channelsOf, SessionList)
  out = out + " map=" + rows.map(r => r.id).joined(separator: ",")
  // 5. filter (tool folding)
  out = out + " filter=" + rows.filter(r => r.n > 1).map(r => r.id).joined(separator: ",")
  // 6. index access (transcript rows)
  out = out + " idx={rows[0].id}{rows[3].id}"
  // 7. slice (live.asuka trims a frame with slice(from, to))
  out = out + " slice=" + rows.slice(1, 3).map(r => r.id).joined(separator: ",")
  return out
}

app {
  Window { title: "probe"; width: 1600; height: 400;
    Column { padding: 16; Text(report()) { lines: 6 } }
  }
}
'''

# What a correct backend answers. Written out rather than computed: a probe that
# derives its expectation from the same expression cannot fail for the reason it
# exists (the M89 lesson).
WANT = ('single=z9 scalar=pqrs intlist=1357 concat=abcd blanks= '
        'pushed=a-b-c-d map=a,b,c,d filter=b,c,d idx=ad slice=b,c')

TOML = '''name = "probe"
id = "dev.roost.probe"
version = "1.0"
build = 1
orientations = ["portrait", "landscape"]
'''


def build(cli, work, zig, name):
    src = work / name
    src.mkdir(parents=True, exist_ok=True)
    (src / 'app.asuka').write_text(APP)
    (src / 'asuka.toml').write_text(TOML)
    env = dict(os.environ, ASUKA_CC='zig', PATH=zig + ':' + os.environ.get('PATH', ''))
    for key in list(env):
        if key.lower().endswith('_proxy'):
            env.pop(key)
    proc = subprocess.run([cli, 'build', '-p', 'web'], cwd=str(src), env=env,
                          capture_output=True, text=True, timeout=1800)
    bundle = src / 'dist/web'
    if proc.returncode != 0 or not (bundle / 'index.html').exists():
        print('BUILD_FAILED {0}: {1}'.format(name, (proc.stdout + proc.stderr)[-800:]))
        return None
    return bundle


def serve(bundle):
    class Handler(http.server.SimpleHTTPRequestHandler):
        def __init__(self, *a, **kw):
            super().__init__(*a, directory=str(bundle), **kw)

        def log_message(self, *a):
            pass

        def guess_type(self, path):
            if path.endswith('.wasm'):
                return 'application/wasm'
            return mimetypes.guess_type(path)[0] or 'application/octet-stream'

    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, 'http://127.0.0.1:{0}'.format(server.server_address[1])


def read_in_chromium(origin):
    from playwright.sync_api import sync_playwright

    with sync_playwright() as pw:
        browser = pw.chromium.launch(args=['--no-sandbox'])
        page = browser.new_page(viewport={'width': 1400, 'height': 400})
        page.goto(origin + '/', wait_until='load', timeout=60000)
        page.wait_for_timeout(4000)
        text = page.evaluate('document.body.innerText').strip()
        browser.close()
    return ' '.join(text.split())


def pinned_web_version():
    """The web CLI version dist.sh and apk.sh both pin (docs/M185-A7.md).

    Read out of the scripts instead of repeated here: the point of the pin is
    that one constant decides the bundle, so a probe with its own copy of the
    number would be the next thing to drift.
    """
    seen = {}
    for name in ('dist.sh', 'apk.sh'):
        text = (repo / 'scripts' / name).read_text()
        m = re.search(r'^ASUKA_WEB_VERSION=(\S+)$', text, re.M)
        seen[name] = m.group(1) if m else None
    if len(set(seen.values())) != 1 or not next(iter(seen.values())):
        return None, seen
    return next(iter(seen.values())), seen


def binary_version(cli):
    """The asuka module version a built CLI carries, or '' if it cannot say."""
    proc = subprocess.run(['go', 'version', '-m', cli], capture_output=True, text=True)
    m = re.search(r'^\s*mod\s+github\.com/egoist/asuka\s+(\S+)', proc.stdout, re.M)
    return m.group(1) if m else ''


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--cli', default=os.environ.get('ASUKA_BIN', ''),
                        help='the web CLI to probe; defaults to the pinned asuka-web')
    parser.add_argument('--baseline', default='')
    parser.add_argument('--keep', action='store_true', help='keep the build tree')
    parser.add_argument('--pin-only', action='store_true',
                        help='only check that the pin is consistent; build nothing')
    args = parser.parse_args()

    pin, seen = pinned_web_version()
    if pin is None:
        print('ASUKA_WASM_JSON=FAIL  dist.sh and apk.sh do not name one ASUKA_WEB_VERSION: {0}'.format(seen))
        return 1
    print('pin: web builds use asuka {0} ({1})'.format(pin, ', '.join(sorted(seen))))

    if not args.cli:
        candidate = os.environ.get('ASUKA_WEB_BIN') or str(
            Path(os.environ.get('GOBIN', str(Path.home() / 'go' / 'bin'))) / 'asuka-web')
        args.cli = candidate

    for name, cli in [('cli', args.cli), ('baseline', args.baseline if not args.pin_only else '')]:
        if cli and (not Path(cli).is_file() or not os.access(cli, os.X_OK)):
            print('ASUKA_WASM_JSON=INCONCLUSIVE  {0} is not executable: {1}'.format(name, cli))
            return 2

    if args.pin_only:
        got = binary_version(args.cli)
        # `(devel)` is what `go install ./cmd/asuka` stamps when the CLI was built
        # from a copied module directory (scripts/asuka-cli.sh does exactly that
        # to apply its v0.1.x patch). It says nothing about which version the
        # source was: pin-only cannot certify it; the runtime probe decides.
        if got and got != '(devel)' and got != pin:
            print('ASUKA_WASM_JSON=FAIL  {0} carries {1!r}, the pin is {2!r}'.format(
                args.cli, got, pin))
            return 1
        if not got or got == '(devel)':
            print('ASUKA_WASM_JSON=INCONCLUSIVE  {0} cannot name its module version; '
                  'run without --pin-only to check what it actually answers'.format(args.cli))
            return 2
        print('ASUKA_WASM_JSON=PASS  the pinned CLI is the one installed')
        return 0

    zig = os.environ.get('ZIG_DIR', '/home/tar/opt/zig-0.17.1')
    if not Path(zig, 'zig').exists():
        found = shutil.which('zig')
        if not found:
            print('ASUKA_WASM_JSON=INCONCLUSIVE  no zig (set ZIG_DIR or put zig on PATH)')
            return 2
        zig = str(Path(found).parent)

    work = Path(tempfile.mkdtemp(prefix='roost-wasmjson-'))
    results = {}
    failures = []
    try:
        for name, cli in [('cli', args.cli), ('baseline', args.baseline)]:
            if not cli:
                continue
            bundle = build(cli, work, zig, name)
            if bundle is None:
                failures.append('{0}: the web build failed'.format(name))
                continue
            server, origin = serve(bundle)
            try:
                text = read_in_chromium(origin)
            finally:
                server.shutdown()
            results[name] = text
            print('{0} ({1}): {2}'.format(name, cli, text))
            if text != WANT:
                failures.append('{0}: want {1!r}, got {2!r}'.format(name, WANT, text))

        if 'cli' in results and 'baseline' in results and results['cli'] != results['baseline']:
            failures.append('the two CLIs disagree on the same source')

        if failures:
            for failure in failures:
                print('FAIL ' + failure)
            print('ASUKA_WASM_JSON=FAIL ({0})'.format(len(failures)))
            return 1
        print('ASUKA_WASM_JSON=PASS  a list of structs reads the same in the browser as on the desktop')
        return 0
    finally:
        if not args.keep:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
