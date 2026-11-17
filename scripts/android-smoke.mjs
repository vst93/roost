// android-smoke.mjs drives the *installed APK* on a real Android userspace — the
// claim every UI report since M9-D2 repeated as a blind spot ("装上去能连 hub 仍
// 未验") and that no `go test` can answer: the shell is Java, the client is wasm
// inside the shell's WebView, and the page comes from the APK's own asset server
// at 127.0.0.1:47810 rather than from a dev server on the host.
//
//   ./scripts/apk.sh && node scripts/android-smoke.mjs
//
// What it proves, in order: the APK installs and starts; the WebView loaded the
// wasm bundle its own package carries; the Hub section of the settings sheet
// accepts a URL + token at phone width without clipping; a real `roostd serve`
// on this machine is reached from the device; sessions, the live SSE stream and
// a transcript come back over CORS + bearer. The hub binds loopback on the host
// — `10.0.2.2` is the emulator's alias for exactly that — so nothing is exposed
// to the LAN and `--allow-non-loopback` is not needed.
//
// It writes nothing durable: the hub gets an explicit --token (so no
// ~/.config/roost/token), the app's own data is cleared first, the backend is
// read-only (`--agent codex` reads jsonl, never a database — D0 rule 5), and the
// only state left behind is the installed APK.
//
// How the WebView is seen: `MainActivity` enables WebView devtools on builds
// whose system type is not "user" (an emulator image is userdebug), so adb can
// forward the page's devtools socket. Playwright cannot attach to a WebView
// (`connectOverCDP` wants browser-level context management), so this script
// speaks CDP directly — `Runtime.evaluate` for the DOM, `Network.responseReceived`
// for what the phone actually fetched. No dependency beyond Node's own fetch and
// WebSocket.
//
//   --apk PATH        the APK to install (default dist/android/roost-*.apk)
//   --hub-host HOST   what the device calls this machine (default 10.0.2.2)
//   --hub-port PORT   hub port on the host (default 7801)
//   --cdp-port PORT   local port forwarded to the WebView (default 9222)
//   --keep            leave the app running and its data in place
//   --skip-install    use whatever is installed; do not install the APK

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..');
const argv = process.argv.slice(2);
const arg = (name, fallback) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : fallback;
};

const pkg = 'dev.vst93.roost';
const activity = `${pkg}/.MainActivity`;
const apk = path.resolve(arg('apk', newestApk()));
const hubHost = arg('hub-host', '10.0.2.2');
const hubPort = Number(arg('hub-port', 7801));
const cdpPort = Number(arg('cdp-port', 9222));
const skipInstall = argv.includes('--skip-install');
const keep = argv.includes('--keep');
const token = `android-${process.pid}`;
const adbBin = adbPath();

let failed = 0;
const log = (ok, what, detail = '') => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${detail ? ` — ${detail}` : ''}`);
  if (!ok) failed++;
};

function adbPath() {
  const sdk = process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT || '';
  for (const c of [sdk && path.join(sdk, 'platform-tools', 'adb'), 'adb']) {
    if (!c) continue;
    const r = spawnSync(c, ['version'], { stdio: 'ignore' });
    if (r.status === 0) return c;
  }
  return 'adb';
}

function newestApk() {
  const dir = path.join(repo, 'dist', 'android');
  if (!fs.existsSync(dir)) return path.join(dir, 'roost.apk');
  const found = fs
    .readdirSync(dir)
    .filter((f) => f.endsWith('.apk'))
    .map((f) => path.join(dir, f))
    .sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
  return found[0] || path.join(dir, 'roost.apk');
}

// adb runs one command and returns stdout, trimmed. Failures are reported as ''
// so a criterion can say what was missing instead of throwing.
function adb(...args) {
  const r = spawnSync(adbBin, args, { encoding: 'utf8' });
  return (r.stdout || '').trim();
}

// --- a real hub -------------------------------------------------------------
// `roostd serve` over the local codex jsonl. It binds loopback on the host: the
// emulator's 10.0.2.2 is the host's own loopback, so the phone reaches it with
// nothing exposed beyond this machine.
let hub = null;
let hubLog = '';
let tmpDir = '';

function startHub(origin) {
  tmpDir = fs.mkdtempSync(path.join(process.env.TMPDIR || '/tmp', 'roost-android-'));
  const bin = path.join(tmpDir, 'roostd');
  const build = spawnSync('go', ['build', '-o', bin, './cmd/roostd'], { cwd: repo, stdio: 'inherit' });
  if (build.status !== 0) throw new Error(`go build ./cmd/roostd exited ${build.status}`);
  hub = spawn(
    bin,
    [
      'serve',
      '--agent', 'codex',
      '--listen', `127.0.0.1:${hubPort}`,
      '--token', token,
      // The phone's origin is its own loopback, not this machine's: the WebView
      // loads the bundle from 127.0.0.1:<port> inside the device.
      '--allow-origin', origin,
    ],
    { stdio: ['ignore', 'pipe', 'pipe'] },
  );
  hub.stdout.on('data', (b) => (hubLog += b));
  hub.stderr.on('data', (b) => (hubLog += b));
  return hub;
}

async function waitHealthz(timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      // /healthz is the hub's one unauthenticated route (a liveness probe).
      const r = await fetch(`http://127.0.0.1:${hubPort}/healthz`);
      if (r.ok) return true;
    } catch {
      /* not up yet */
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

// --- a page over raw CDP ----------------------------------------------------
// One target, one socket: `Runtime.evaluate` returns the value of an expression,
// so every check below is a question asked of the real page inside the WebView.
async function attach(port) {
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const target = targets.find((t) => t.type === 'page' && /^http:\/\/127\.0\.0\.1/.test(t.url || '')) || targets.find((t) => t.type === 'page');
  if (!target) throw new Error('no page target on the devtools socket');
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.onopen = resolve;
    ws.onerror = () => reject(new Error(`could not open ${target.webSocketDebuggerUrl}`));
  });

  let next = 0;
  const pending = new Map();
  const responses = [];
  const consoleErrors = [];
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id && pending.has(m.id)) {
      const { resolve, reject } = pending.get(m.id);
      pending.delete(m.id);
      if (m.error) reject(new Error(`${m.error.message} (${m.error.code})`));
      else resolve(m.result);
      return;
    }
    if (m.method === 'Network.responseReceived') {
      const u = m.params.response.url;
      if (u.includes('/api/v1/')) responses.push({ url: u, status: m.params.response.status });
    }
    if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') {
      const text = m.params.args.map((a) => a.value ?? a.description ?? '').join(' ');
      // Go's log writes to stderr, which the browser reports as an error-level
      // console line: that is the app saying where it connected, not a failure.
      if (/^\d{4}\/\d\d\/\d\d .*\broost: /.test(text)) return;
      if (/net::ERR_(INTERNET_DISCONNECTED|CONNECTION_RESET|CONNECTION_CLOSED|EMPTY_RESPONSE|FAILED)/.test(text)) return;
      if (text) consoleErrors.push(text);
    }
  };

  const send = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const id = ++next;
      pending.set(id, { resolve, reject });
      ws.send(JSON.stringify({ id, method, params }));
    });

  await send('Runtime.enable');
  await send('Network.enable');
  const evaluate = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.text || 'evaluate failed');
    return r.result.value;
  };
  return {
    evaluate,
    responses,
    consoleErrors,
    close: () => {
      try {
        ws.close();
      } catch {
        /* already gone */
      }
    },
  };
}

// press is asuka's own tap: its pressables listen for pointerdown/up with
// isPrimary, which a bare click() does not produce.
const press = (cdp, text) =>
  cdp.evaluate(`(() => {
    const wanted = ${JSON.stringify(text)};
    const els = [...document.querySelectorAll('.asuka-text, .asuka-bar-title, .asuka-sidebar-item span, .asuka-button-title')];
    const el = els.find((e) => e.textContent.trim() === wanted && e.getBoundingClientRect().width > 0);
    if (!el) return false;
    const target = el.closest('div[role=button], button, a[href]') || el;
    const r = target.getBoundingClientRect();
    const at = { bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
      pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 };
    target.dispatchEvent(new PointerEvent('pointerdown', at));
    target.dispatchEvent(new PointerEvent('pointerup', at));
    target.dispatchEvent(new MouseEvent('click', at));
    return true;
  })()`);

// fill types into an asuka field the way a keyboard does: the framework reads
// the input event, so setting .value alone would not reach it.
const fill = (cdp, nth, value) =>
  cdp.evaluate(`(() => {
    const el = document.querySelectorAll('input.asuka-field')[${nth}];
    if (!el) return false;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(el, ${JSON.stringify(value)});
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return true;
  })()`);

const pressRow = (cdp) =>
  cdp.evaluate(`(() => {
    const chrome = new Set(['Refresh', 'New session', 'Settings', '↑', 'Done', 'Send', 'Cancel', 'Save', 'Test connection']);
    for (const el of document.querySelectorAll('div[role=button]')) {
      const t = el.textContent.trim().split('\\n')[0].trim();
      if (!t || chrome.has(t)) continue;
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) continue;
      const at = { bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
        pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 };
      el.dispatchEvent(new PointerEvent('pointerdown', at));
      el.dispatchEvent(new PointerEvent('pointerup', at));
      el.dispatchEvent(new MouseEvent('click', at));
      return t;
    }
    return '';
  })()`);

const bodyText = (cdp) => cdp.evaluate('document.body.innerText');

async function waitForText(cdp, re, timeoutMs = 25000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (re.test(await bodyText(cdp))) return true;
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

// geometry is not a look at the screen: at phone width the settings sheet is a
// two-column form squeezed into 411 points, and "the field is there" says
// nothing about whether half of it is off the viewport.
const controlsFit = (cdp) =>
  cdp.evaluate(`(() => {
    const w = window.innerWidth;
    const fields = [...document.querySelectorAll('input.asuka-field')].map((e) => {
      const r = e.getBoundingClientRect();
      return { left: Math.round(r.left), right: Math.round(r.right), width: Math.round(r.width) };
    });
    return { viewport: w, fields, buttons: [...document.querySelectorAll('.asuka-text')].filter((e) => ['Save','Done','Test connection'].includes(e.textContent.trim())).map((e) => Math.round(e.getBoundingClientRect().right)) };
  })()`);

// --- main ------------------------------------------------------------------
if (!skipInstall && !fs.existsSync(apk)) {
  console.error(`no APK at ${apk} — run ./scripts/apk.sh first`);
  process.exit(2);
}

const serial = adb('devices')
  .split('\n')
  .slice(1)
  .map((l) => l.split(/\s+/))
  .find((c) => c[1] === 'device');
log(!!serial, 'a device is attached', serial ? `${serial[0]} · API ${adb('shell', 'getprop', 'ro.build.version.sdk')} · ${adb('shell', 'wm', 'size').split(':').pop().trim()}` : adb('devices'));
if (!serial) {
  console.log('ANDROID_SMOKE=FAIL');
  process.exit(1);
}

if (!skipInstall) {
  const inst = spawnSync(adbBin, ['install', '-r', apk], { encoding: 'utf8' });
  const ok = /Success/.test((inst.stdout || '') + (inst.stderr || ''));
  log(ok, 'the APK installs', ok ? `${path.basename(apk)} · ${fs.statSync(apk).size} bytes` : (inst.stderr || inst.stdout).trim().slice(0, 300));
  if (!ok) {
    console.log('ANDROID_SMOKE=FAIL');
    process.exit(1);
  }
}
log(adb('shell', 'pm', 'path', pkg).includes('package:'), 'the package is on the device', adb('shell', 'pm', 'path', pkg));

// A first run: localStorage empty, so the window has no hub and says so.
if (!keep) adb('shell', 'pm', 'clear', pkg);
adb('shell', 'am', 'force-stop', pkg);
const started = adb('shell', 'am', 'start', '-W', '-n', activity);
const pid = adb('shell', 'pidof', pkg);
log(/Status: ok/.test(started) && pid !== '', 'the activity starts', pid ? `pid ${pid}` : started.replace(/\n/g, ' ').slice(0, 200));

// The devtools socket is named after the app's pid; adb's abstract-socket
// forwarding is what lets a host-side client talk to the phone's WebView.
const sockets = adb('shell', 'cat', '/proc/net/unix');
const sock = (sockets.match(new RegExp(`@?(webview_devtools_remote_${pid})`)) || [])[1];
log(!!sock, 'the WebView offers a devtools socket', sock || 'not found in /proc/net/unix (is the system build "user"?)');
if (!sock) {
  console.log('ANDROID_SMOKE=FAIL');
  process.exit(1);
}
adb('forward', `tcp:${cdpPort}`, `localabstract:${sock}`);

let cdp = null;
try {
  cdp = await attach(cdpPort);
  const url = await cdp.evaluate('location.href');
  const origin = (url.match(/^(http:\/\/127\.0\.0\.1:\d+)/) || [])[1] || '';
  // The bundle is the APK's own: the shell serves it from loopback inside the
  // device, so this URL is the proof that assets/www came out of the package.
  log(!!origin, "the page came from the APK's own asset server", url);

  const alive = await waitForText(cdp, /Set a hub to continue/, 30000);
  log(alive, 'the wasm app rendered its first frame in the phone WebView', alive ? '' : (await bodyText(cdp)).slice(0, 200));

  // The hub starts after the page is up: its --allow-origin must be this
  // WebView's own origin (the device's loopback port), which is only known once
  // the shell has picked a port for its asset server.
  startHub(origin);
  log(await waitHealthz(), 'a real roostd hub is up on this machine', `127.0.0.1:${hubPort} (the device reaches it as ${hubHost})`);

  // --- settings at phone width, driven as a person would ---
  // The door is the connect pane's "Open settings", not the sidebar's
  // "Settings" entry: since M78-B15 a window narrower than phoneWindow opens
  // with the session column put away, so on a first run (no hub yet) the sidebar
  // entry is not on screen at all — only the guidance and its two ways out are.
  const firstRun = await bodyText(cdp);
  log(
    /Open settings/.test(firstRun),
    'the first-run phone offers a way into settings',
    /Set a hub to continue/.test(firstRun) ? 'guidance + Open settings' : firstRun.slice(0, 80),
  );
  log(await press(cdp, 'Open settings'), 'Open settings opens the sheet on the phone');
  let fields = 0;
  for (let i = 0; i < 50 && fields < 2; i++) {
    fields = await cdp.evaluate("document.querySelectorAll('input.asuka-field').length");
    if (fields < 2) await new Promise((r) => setTimeout(r, 200));
  }
  log((await fill(cdp, 0, `http://${hubHost}:${hubPort}`)) && (await fill(cdp, 1, token)), 'the settings sheet takes Hub URL + Token', `${fields} field(s)`);

  const fit = await controlsFit(cdp);
  const clipped = fit.fields.filter((f) => f.width <= 0 || f.left < 0 || f.right > fit.viewport + 1);
  log(fit.fields.length > 0 && clipped.length === 0, 'the fields fit the phone viewport', `viewport ${fit.viewport}px · ` + fit.fields.map((f) => `${f.width}px @${f.left}`).join(', '));

  await press(cdp, 'Save');
  await new Promise((r) => setTimeout(r, 600));
  const doneVisible = await cdp.evaluate("[...document.querySelectorAll('.asuka-text')].some((e) => e.textContent.trim() === 'Done')");
  if (doneVisible) await press(cdp, 'Done').catch(() => {});

  // --- the hub's answer, on the device ---
  const sessions = await waitForText(cdp, /[1-9]\d* sessions?/);
  const text = await bodyText(cdp);
  log(sessions, 'sessions arrived from the hub to the phone (CORS + bearer)', (text.match(/(\d+) sessions?/) || ['?'])[0]);
  log(!/Set a hub to continue/.test(text), 'the connect guidance is gone after Save');
  log(
    cdp.responses.some((r) => r.url.includes('/api/v1/sessions') && r.status === 200),
    'the device fetched /api/v1/sessions with 200',
    cdp.responses.filter((r) => r.url.includes('/sessions')).map((r) => r.status).join(',') || 'no response seen',
  );
  // The feed is gated by the hub's own answer: `--agent codex` has no event
  // subscription, so the hub advertises watch:false and the app deliberately
  // opens no stream (M96-S13). Asking for /events here would be asking the
  // device to do something the window is right not to do. So the criterion is
  // the pair: the hub's bit, and the stream's presence matching it.
  const agentsAnswer = await fetch(`http://127.0.0.1:${hubPort}/api/v1/agents`, {
    headers: { Authorization: `Bearer ${token}` },
  }).then((r) => r.json());
  const watch = agentsAnswer?.agents?.[0]?.watch === true;
  const streams = cdp.responses.filter((r) => r.url.includes('/api/v1/events')).map((r) => r.status);
  log(
    watch ? streams.includes(200) : streams.length === 0,
    watch ? 'the device opened the live SSE stream' : 'no stream, because the hub says this agent never pushes',
    `watch:${watch} · events:${streams.join(',') || 'none'}`,
  );

  // --- one session: the transcript is the same hub again ---
  // M78-B15: 393 points is less than the 700 the two panes need, so the phone
  // opens on the transcript and the list is behind the header's button. This is
  // the device-side half of that rule (app/narrow_test.go is the other).
  await new Promise((r) => setTimeout(r, 400));
  const firstScreen = await bodyText(cdp);
  log(
    /Tap Sessions to pick one\./.test(firstScreen) && !/New session/.test(firstScreen),
    'the phone opens on the transcript, with the list behind the header button',
    firstScreen.includes('Tap Sessions to pick one.') ? 'the hint names the button' : 'no hint seen',
  );
  log((await press(cdp, 'Sessions')) && (await waitForText(cdp, /New session/, 8000)), 'the header button brings the list up');
  await new Promise((r) => setTimeout(r, 800));
  const clicked = await pressRow(cdp);
  log(clicked !== '', 'a session row was tap-able', clicked.slice(0, 60));
  log(!/New session/.test(await bodyText(cdp)), 'picking that row put the list away again');
  let gone = false;
  const deadline = Date.now() + 15000;
  while (clicked && Date.now() < deadline) {
    if (!/Pick a session/.test(await bodyText(cdp))) {
      gone = true;
      break;
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  log(gone, 'the transcript replaced the empty picker');
  {
    const until = Date.now() + 15000;
    while (Date.now() < until && !cdp.responses.some((r) => /\/transcript/.test(r.url) && r.status === 200)) {
      await new Promise((r) => setTimeout(r, 200));
    }
  }
  log(
    cdp.responses.some((r) => /\/transcript/.test(r.url) && r.status === 200),
    'the transcript came from the hub to the phone (200)',
    cdp.responses.filter((r) => /\/transcript/.test(r.url)).map((r) => r.status).join(',') || 'no read seen',
  );
  log(cdp.consoleErrors.length === 0, 'the WebView logged no errors', cdp.consoleErrors.slice(0, 2).join(' | '));
} finally {
  if (cdp) cdp.close();
  adb('forward', '--remove', `tcp:${cdpPort}`);
  if (hub) hub.kill('SIGTERM');
  if (tmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
  if (!keep) adb('shell', 'am', 'force-stop', pkg);
}

if (hubLog && process.env.SMOKE_DEBUG) console.log(`--- hub log:\n${hubLog.slice(-2000)}`);
console.log(failed === 0 ? 'ANDROID_SMOKE=PASS' : `ANDROID_SMOKE=FAIL (${failed})`);
process.exit(failed === 0 ? 0 : 1);
