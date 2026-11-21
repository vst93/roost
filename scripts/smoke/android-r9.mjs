// R9 — the rewritten (Asuka v0.2) app on a real phone: list, transcript, send,
// reply, and the two phone rules that a desktop window never exercises.
//
//   ./scripts/apk.sh --out /tmp/r9apk && node scripts/smoke/android-r9.mjs --apk /tmp/r9apk/roost-0.2.0.apk
//
// Why a new shard and not scripts/android-smoke.mjs: that one drives the app
// M170 replaced. Its door is "Open settings" on a first-run screen the Asuka
// app does not have (this one shows the connect form inline), so every check
// after the first fails for a reason that is about the old app, not this one.
// The old shard stays as the record of the Go client; this is the phone proof
// for what ships now.
//
// What it proves, in order, and each one is a question about the *device*:
//
//   - the APK installs and the wasm bundle comes out of the APK's own assets
//     (the page's origin is the shell's loopback asset server, not this host);
//   - the connect form fits a 412-point phone and reaches a real hub through
//     `adb reverse` (the hub still binds loopback only — nothing on the LAN);
//   - the list on screen is the hub's list: same count, and the first rows'
//     titles are byte-for-byte the ones the hub returned;
//   - picking a row replaces the list with the transcript (one screen, not two
//     squeezed columns) and the transcript is the hub's;
//   - a typed prompt reaches the hub: the marker is on screen *and* the hub's
//     own transcript grew by exactly two events, one of them the marker;
//   - the reply is the hub's reply, read back from the hub after the turn;
//   - every pressable control and field is at least 48dp on this phone, and the
//     composer's lower edge clears the gesture bar — both measured in pixels on
//     the device, not in points in a test;
//   - back returns to the list, and the WebView logged no errors.
//
// It writes nothing durable: the hub gets an explicit --token, the app's data
// is cleared first, the AVD lives under ~/.config/roost/avd (D0 rule 1), and
// the only thing left behind is the installed APK.
//
//   --apk PATH      the APK to install (default dist/android/roost-*.apk)
//   --hub-port N    hub port on this machine (default 7801)
//   --keep          leave the app installed and running

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../..');
const argv = process.argv.slice(2);
const arg = (name, fallback) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : fallback;
};

const pkg = 'dev.vst93.roost';
const activity = `${pkg}/.MainActivity`;
const hubPort = Number(arg('hub-port', 7801));
const cdpPort = Number(arg('cdp-port', 9222));
const keep = argv.includes('--keep');
const outDir = path.resolve(arg('shots', path.join(repo, 'docs/probes/m181-r9')));
const apk = path.resolve(arg('apk', newestApk()));
const token = `r9-${process.pid}`;
const hermes = process.env.ROOST_HERMES_URL || 'http://127.0.0.1:9119';
const hermesTokenFile = path.join(process.env.HOME || '/root', '.hermes/secrets/dashboard-session-token');
const sdk = process.env.ANDROID_HOME || process.env.ANDROID_SDK_ROOT || '';
const adbBin = sdk ? path.join(sdk, 'platform-tools', 'adb') : 'adb';

let failed = 0;
const log = (ok, what, detail = '') => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${detail ? ` — ${detail}` : ''}`);
  if (!ok) failed++;
};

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

const adb = (...args) => (spawnSync(adbBin, args, { encoding: 'utf8' }).stdout || '').trim();

// --- the device's own numbers ------------------------------------------------
// Everything below is the phone answering about itself: dp come from the
// density the phone reports, and the gesture bar from the window manager's own
// insets. A number this script invented would be a number about this script.
function deviceGeometry() {
  const size = adb('shell', 'wm', 'size').split(':').pop().trim().split('x').map(Number);
  const density = Number((adb('shell', 'wm', 'density').match(/Physical density:\s*(\d+)/) || [])[1] || 0);
  const insets = adb('shell', 'dumpsys', 'window');
  const m = insets.match(/overrideNonDecorInsets=\[(-?\d+),(-?\d+)\]\[(-?\d+),(-?\d+)\]/);
  const bottomInset = m ? Number(m[4]) : 0;
  return { width: size[0], height: size[1], density, bottomInset, barTop: size[1] - bottomInset };
}

// --- a real hub over a real model -------------------------------------------
let hub = null;
let hubLog = '';
let tmpDir = '';

function startHub() {
  tmpDir = fs.mkdtempSync(path.join(process.env.TMPDIR || '/tmp', 'roost-r9-'));
  const bin = path.join(tmpDir, 'roostd');
  const build = spawnSync('go', ['build', '-o', bin, './cmd/roostd'], { cwd: repo, stdio: 'inherit' });
  if (build.status !== 0) throw new Error(`go build ./cmd/roostd exited ${build.status}`);
  const args = [
    'serve',
    '--agent', 'hermes',
    '--listen', `127.0.0.1:${hubPort}`,
    '--token', token,
    '--hermes-url', hermes,
    // The page's origin is the device's own loopback: `adb reverse` makes the
    // phone's 127.0.0.1:47810 land on the shell's asset server, and the hub has
    // to name that origin or the browser refuses the answer (CORS).
    '--allow-origin', 'http://127.0.0.1:47810',
  ];
  if (fs.existsSync(hermesTokenFile)) args.push('--hermes-token', fs.readFileSync(hermesTokenFile, 'utf8').trim());
  hub = spawn(bin, args, { stdio: ['ignore', 'pipe', 'pipe'] });
  hub.stdout.on('data', (b) => (hubLog += b));
  hub.stderr.on('data', (b) => (hubLog += b));
  return hub;
}

async function waitHealthz(timeoutMs = 25000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      if ((await fetch(`http://127.0.0.1:${hubPort}/healthz`)).ok) return true;
    } catch {
      /* not up yet */
    }
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

const hubGet = async (route) =>
  (await fetch(`http://127.0.0.1:${hubPort}${route}`, { headers: { Authorization: `Bearer ${token}` } })).json();

// --- the page, over raw CDP --------------------------------------------------
// Playwright cannot attach to a WebView; `adb forward` + the devtools socket is
// how the phone's own page is asked questions.
async function attach(port) {
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const target = targets.find((t) => t.type === 'page' && /^http:\/\/127\.0\.0\.1/.test(t.url || ''));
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
      if (/^\d{4}\/\d\d\/\d\d .*\broost: /.test(text)) return;
      if (/net::ERR_(INTERNET_DISCONNECTED|CONNECTION_RESET|CONNECTION_CLOSED|EMPTY_RESPONSE|FAILED|ABORTED)/.test(text)) return;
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
  const shot = async (name) => {
    const r = await send('Page.captureScreenshot', { format: 'png' });
    fs.writeFileSync(path.join(outDir, name), Buffer.from(r.data, 'base64'));
  };
  return {
    evaluate,
    shot,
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

// asuka's pressables listen for pointerdown/up with isPrimary; a bare click()
// never reaches them. This is the same dispatch the framework's own web host
// produces for a finger.
const pressScript = (text) => `(() => {
  const wanted = ${JSON.stringify(text)};
  const els = [...document.querySelectorAll('.asuka-button, .asuka-button-title, .asuka-text')];
  const el = els.find((e) => e.textContent.trim() === wanted && e.getBoundingClientRect().width > 0);
  if (!el) return false;
  const target = el.closest('[role=button], button') || el;
  const r = target.getBoundingClientRect();
  if (r.width <= 0 || r.height <= 0) return false;
  const at = { bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
    pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2 };
  target.dispatchEvent(new PointerEvent('pointerdown', at));
  target.dispatchEvent(new PointerEvent('pointerup', at));
  target.dispatchEvent(new MouseEvent('click', at));
  return true;
})()`;

const fillScript = (nth, value) => `(() => {
  const el = document.querySelectorAll('input.asuka-field')[${nth}];
  if (!el) return false;
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
  setter.call(el, ${JSON.stringify(value)});
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return true;
})()`;

// The first row is the first pressable that is not chrome: the list's own
// buttons are the only ones whose label is a session title.
const pressRowScript = `(() => {
  const chrome = new Set(['Settings', 'Connect / Refresh', 'Back to sessions',
    'Refresh conversation', 'Check again', 'Send', 'Done', 'Save', 'Test connection']);
  for (const el of document.querySelectorAll('[role=button]')) {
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
})()`;

const bodyText = (cdp) => cdp.evaluate('document.body.innerText');

async function waitForText(cdp, re, timeoutMs = 30000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (re.test(await bodyText(cdp))) return true;
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

// The two phone rules, measured on the rendered page in the phone's own dp.
// `dpr` and `density` are both the device's: a 44-point field on a 420dpi phone
// is 44.2dp, and the contract's floor is 48.
const measureScript = (dpr, density) => `(() => {
  const dp = (css) => css * ${dpr} * 160 / ${density};
  const small = [];
  for (const el of document.querySelectorAll('[role=button], input.asuka-field')) {
    const r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) continue;
    const w = dp(r.width), h = dp(r.height);
    if (w < 47.5 || h < 47.5) {
      small.push({ label: (el.textContent || el.placeholder || '').trim().slice(0, 32),
        w: Math.round(w * 10) / 10, h: Math.round(h * 10) / 10 });
    }
  }
  const composer = [...document.querySelectorAll('input.asuka-field')]
    .find((e) => /Message|Message this session/.test(e.placeholder || ''));
  return {
    small,
    viewport: { w: innerWidth, h: innerHeight, dpr: ${dpr} },
    composerBottomPx: composer ? Math.round(composer.getBoundingClientRect().bottom * ${dpr}) : null,
  };
})()`;

// --- main -------------------------------------------------------------------
fs.mkdirSync(outDir, { recursive: true });

if (!fs.existsSync(apk)) {
  console.error(`no APK at ${apk} — run ./scripts/apk.sh first`);
  process.exit(2);
}

const serial = adb('devices')
  .split('\n')
  .slice(1)
  .map((l) => l.split(/\s+/))
  .find((c) => c[1] === 'device');
const geo = serial ? deviceGeometry() : { width: 0, height: 0, density: 0, bottomInset: 0, barTop: 0 };
log(!!serial, 'a device is attached', serial ? `${serial[0]} · API ${adb('shell', 'getprop', 'ro.build.version.sdk')} · ${geo.width}x${geo.height} · ${geo.density}dpi` : adb('devices'));
if (!serial) {
  console.log('ANDROID_R9=FAIL');
  process.exit(1);
}

const inst = spawnSync(adbBin, ['install', '-r', apk], { encoding: 'utf8' });
const installed = /Success/.test((inst.stdout || '') + (inst.stderr || ''));
log(installed, 'the APK installs', installed ? `${path.basename(apk)} · ${fs.statSync(apk).size} bytes` : (inst.stderr || inst.stdout).trim().slice(0, 300));
if (!installed) {
  console.log('ANDROID_R9=FAIL');
  process.exit(1);
}

if (!keep) adb('shell', 'pm', 'clear', pkg);
adb('shell', 'am', 'force-stop', pkg);
// The hub binds loopback on this machine; `adb reverse` is what lets the phone's
// own 127.0.0.1 reach it, so nothing has to be exposed to the LAN and the app's
// "http only on loopback" rule holds on the device exactly as it does on a desk.
adb('reverse', `tcp:${hubPort}`, `tcp:${hubPort}`);
const started = adb('shell', 'am', 'start', '-W', '-n', activity);
const pid = adb('shell', 'pidof', pkg);
log(/Status: ok/.test(started) && pid !== '', 'the activity starts', pid ? `pid ${pid}` : started.replace(/\n/g, ' ').slice(0, 200));

const sockets = adb('shell', 'cat', '/proc/net/unix');
const sock = (sockets.match(new RegExp(`@?(webview_devtools_remote_${pid})`)) || [])[1];
log(!!sock, 'the WebView offers a devtools socket', sock || 'not found in /proc/net/unix (is the system build "user"?)');
if (!sock) {
  console.log('ANDROID_R9=FAIL');
  process.exit(1);
}
adb('forward', `tcp:${cdpPort}`, `localabstract:${sock}`);

let cdp = null;
try {
  cdp = await attach(cdpPort);
  const url = await cdp.evaluate('location.href');
  const origin = (url.match(/^(http:\/\/127\.0\.0\.1:\d+)/) || [])[1] || '';
  log(!!origin, "the page came from the APK's own asset server", url);
  log(await waitForText(cdp, /Read sessions from your running hub/, 30000), 'the wasm app rendered its first frame in the phone WebView');
  await cdp.shot('01-android-first-run.png');
  // The address help is the one sentence that depends on the window's width:
  // this app refuses http to any host but loopback (app/net/web/net.js, copied
  // from the desktop C), so "use http://127.0.0.1 locally" is a promise a phone
  // cannot keep. Both halves are asserted, so neither can become the only one.
  const firstRun = await bodyText(cdp);
  log(/adb reverse/.test(firstRun) && !/Use HTTPS for a remote hub, or http:\/\/127\.0\.0\.1:PORT locally/.test(firstRun),
    'the phone gets the address help it can act on, not the desk’s',
    (firstRun.match(/On a phone[^\n]*/) || [''])[0].slice(0, 90) || 'the desk sentence is on screen');

  // --- a real hub, then the connect form at phone width ---
  startHub();
  log(await waitHealthz(), 'a real roostd hub is up on this machine', `127.0.0.1:${hubPort} (reached from the phone through adb reverse)`);
  const hubPage = await hubGet('/api/v1/sessions?limit=0');
  log(hubPage.count > 0 && hubPage.count === hubPage.sessions.length, 'the hub has real sessions', `${hubPage.count} from hermes`);

  log(
    (await cdp.evaluate(fillScript(0, `http://127.0.0.1:${hubPort}`))) && (await cdp.evaluate(fillScript(1, token))),
    'the connect form takes Hub address + Token on the phone',
  );
  const formFit = await cdp.evaluate(`(() => {
    const w = innerWidth;
    return [...document.querySelectorAll('input.asuka-field')].map((e) => {
      const r = e.getBoundingClientRect();
      return { left: Math.round(r.left), right: Math.round(r.right), width: Math.round(r.width) };
    });
  })()`);
  const viewportWidth = await cdp.evaluate('innerWidth');
  const clipped = formFit.filter((f) => f.width <= 0 || f.left < 0 || f.right > viewportWidth + 1);
  log(formFit.length === 2 && clipped.length === 0, 'both fields fit the phone viewport',
    `viewport ${viewportWidth}px · ` + formFit.map((f) => `${f.width}px @${f.left}`).join(', '));
  log(await cdp.evaluate(pressScript('Connect / Refresh')), 'Connect is pressed');

  // --- the list is the hub's list ---
  const listed = await waitForText(cdp, new RegExp(`Connected · ${hubPage.count} sessions`));
  log(listed, 'the list on the phone is the hub’s own count', listed ? `${hubPage.count} sessions` : (await bodyText(cdp)).slice(0, 200));
  const listText = await bodyText(cdp);
  const titles = hubPage.sessions.slice(0, 5).map((s) => s.title).filter(Boolean);
  const missing = titles.filter((t) => !listText.includes(t));
  log(titles.length > 0 && missing.length === 0, 'the first rows’ titles are the hub’s, byte for byte',
    missing.length ? `missing: ${missing.join(' | ').slice(0, 120)}` : titles.map((t) => t.slice(0, 24)).join(' | '));
  await cdp.shot('02-android-list.png');

  // --- one screen at a time, and the row opens the transcript ---
  const clicked = await cdp.evaluate(pressRowScript);
  log(clicked !== '', 'a session row is tap-able', clicked.slice(0, 60));
  const opened = await waitForText(cdp, /events · hermes|Conversation/, 25000);
  const afterOpen = await bodyText(cdp);
  log(opened, 'picking a row replaces the list with the transcript');
  log(!/Connect \/ Refresh/.test(afterOpen) && !/Connected · \d+ sessions/.test(afterOpen),
    'the phone shows one screen, not two squeezed columns',
    /Connect \/ Refresh/.test(afterOpen) ? 'the connect form is still on screen' : 'the list is gone');
  await cdp.shot('03-android-transcript.png');

  // --- the transcript is the hub's ---
  const sessionId = (afterOpen.match(/\b(\d{8}_\d{6}_[0-9a-f]+)\b/) || [])[1] || hubPage.sessions[0].id;
  const before = await hubGet(`/api/v1/agents/hermes/sessions/${sessionId}/transcript?limit=0`);
  const beforeEvents = (before.events || []).length;
  const lastText = [...(before.events || [])].reverse().find((e) => e.role === 'assistant' && e.text);
  const transcriptIsHubs = lastText ? (await bodyText(cdp)).includes(String(lastText.text).slice(0, 40)) : false;
  log(transcriptIsHubs, 'the transcript on screen is the hub’s', lastText ? `${beforeEvents} events · “${String(lastText.text).slice(0, 40)}” on screen` : 'the hub returned no assistant text');

  // --- a turn: the marker goes up, the hub records it, the reply lands ---
  const marker = `R9_ANDROID_${process.pid}`;
  const composerFilled = await cdp.evaluate(`(() => {
    const el = [...document.querySelectorAll('input.asuka-field')].find((e) => /Message/.test(e.placeholder || ''));
    if (!el) return false;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(el, ${JSON.stringify(marker)});
    el.dispatchEvent(new Event('input', { bubbles: true }));
    return true;
  })()`);
  log(composerFilled, 'the composer takes a typed prompt');
  log(await cdp.evaluate(pressScript('Send')), 'Send is pressed');

  const answered = await waitForText(cdp, /sent · hub 200/, 240000);
  log(answered, 'the hub answered the send', answered ? 'sent · hub 200' : (await bodyText(cdp)).slice(-200));
  const after = await hubGet(`/api/v1/agents/hermes/sessions/${sessionId}/transcript?limit=0`);
  const afterEvents = (after.events || []).length;
  const recorded = (after.events || []).some((e) => e.role === 'user' && String(e.text).includes(marker));
  log(afterEvents === beforeEvents + 2 && recorded, 'the hub recorded exactly this turn',
    `${beforeEvents} -> ${afterEvents} events, marker present: ${recorded}`);
  const reply = [...(after.events || [])].reverse().find((e) => e.role === 'assistant' && e.text);
  const replyOnScreen = reply ? (await bodyText(cdp)).includes(String(reply.text).slice(0, 40)) : false;
  log(replyOnScreen, 'the reply on screen is the hub’s reply', reply ? `“${String(reply.text).slice(0, 48)}”` : 'no assistant reply');
  await cdp.shot('04-android-replied.png');

  // --- the two phone rules, measured in the phone's dp and pixels ---
  const geo2 = deviceGeometry();
  const dpr = await cdp.evaluate('devicePixelRatio');
  const measured = await cdp.evaluate(measureScript(dpr, geo2.density || 420));
  log(measured.small.length === 0, 'every press target and field is at least 48dp',
    measured.small.length ? measured.small.map((s) => `${s.label || '(field)'} ${s.w}x${s.h}dp`).join(', ') : `${measured.viewport.w}pt viewport · ${geo2.density}dpi`);
  const barTop = geo2.barTop;
  log(measured.composerBottomPx !== null && measured.composerBottomPx <= barTop,
    'the composer clears the gesture bar',
    measured.composerBottomPx === null ? 'no composer found' : `composer bottom ${measured.composerBottomPx}px · gesture bar from ${barTop}px`);

  // --- back to the list ---
  log(await cdp.evaluate(pressScript('Back to sessions')), 'Back to sessions is pressed');
  log(await waitForText(cdp, /Connected · \d+ sessions/, 15000), 'back returns to the list');

  log(cdp.consoleErrors.length === 0, 'the WebView logged no errors', cdp.consoleErrors.slice(0, 2).join(' | '));
  log(cdp.responses.some((r) => r.url.includes('/api/v1/sessions') && r.status === 200), 'the device fetched /api/v1/sessions with 200',
    cdp.responses.filter((r) => r.url.includes('/sessions')).map((r) => r.status).join(',') || 'no response seen');
} finally {
  if (cdp) cdp.close();
  adb('forward', '--remove', `tcp:${cdpPort}`);
  adb('reverse', '--remove', `tcp:${hubPort}`);
  if (hub) hub.kill('SIGTERM');
  if (tmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
  if (!keep) adb('shell', 'am', 'force-stop', pkg);
}

if (hubLog && process.env.SMOKE_DEBUG) console.log(`--- hub log:\n${hubLog.slice(-2000)}`);
console.log(failed === 0 ? 'ANDROID_R9=PASS' : `ANDROID_R9=FAIL (${failed})`);
process.exit(failed === 0 ? 0 : 1);
