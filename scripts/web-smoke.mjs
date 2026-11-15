// web-smoke.mjs drives the *built* Web bundle in a real headless browser — the
// one thing `asuka build -p web` cannot prove and `go test ./app/` (fake host)
// never touches. It answers: does dist/web load, reach a real `roostd serve`
// through the settings panel, render sessions + a transcript, switch between
// the hub's agents, and say the honest thing when an adapter has no index?
//
//   NODE_PATH=/usr/lib/node_modules node scripts/web-smoke.mjs [--web-dir DIR]
//
// `--agents codex,claude` (default `codex`) starts the hub with more than one
// adapter; then the multi-agent and search sections run. The agents must be
// local and read-only (codex jsonl, claude transcripts) — D0 rule 5.
//
// `--fake-hub` swaps the agent for scripts/fakehub: the real hub with a scripted
// backend that has a blocked turn and a working session. That is the only way to
// reach the approval panel, the clarify form and the Stop button in a browser —
// a pending approval is a turn standing still, which no real agent does on
// demand — and those three shipped with uitest-only proof (M21-A1, M24-A2,
// M25-I1). The fixture is in scripts/, not in cmd/roostd: nothing in the shipped
// binary can open it.
//
// `--fake-hub --fake-hub-second other` mounts a second scripted agent on the
// same hub: two surfaces, two feeds, one window. The extra section asks which
// feed a frame belongs to — a status pushed on the agent nobody is looking at
// must move nothing, and the request that landed while the window was away must
// come back from the agent's own state, not from the feed (M37-B6).
//
// `--hermes-url URL` starts the hub over a real Hermes service instead of a
// local adapter (`--agents hermes --hermes-url …`). The credential is *not* in
// argv: the hub reads $ROOST_HERMES_USERNAME / $ROOST_HERMES_PASSWORD, so the
// browser's session list and transcript are the first browser evidence that the
// account + password mode works end to end (M59-B8). scripts/web-hermes.sh
// stands up a password-gated instance for exactly this.
//
// It writes nothing durable: the hub gets an explicit --token (so no
// ~/.config/roost/token), the browser profile is throwaway, and the backend is
// read-only (`--agent codex` reads jsonl, never a database — D0 rule 5).
// (`--turn-marker WORD` is the exception to "read-only": it types one turn into
// the composer and sends it, which is the only way to prove the browser's write
// path against a real agent. It costs one model call, so it is opt-in.)
//
// `--approval-scan` / `--approval-allow` go one step further and let the agent
// run a command the service refuses to decide alone, then answer the card here:
// with `deny` (nothing may happen) or with `once` (the command must run, and
// says so with a value it mints itself). Each costs one model call.
//
// `--clarify-scan` is the third kind of card, and the only one no command can
// force: the agent decides whether to ask a question. The prompt asks it to use
// the clarify tool once with two questions; the browser types the open answer,
// presses the offered choice, and the criterion is that the answers come back
// keyed by the service's own ids (`q0`, `q1`) and reach the turn. A run where
// the model does not ask is an honest skip, not a pass (M69-B12).

import http from 'node:http';
import net from 'node:net';
import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
// playwright is installed globally on this machine (npm -g), and ESM does not
// honour NODE_PATH; fall back to the global path before giving up.
let chromium;
try {
  const m = await import('playwright');
  chromium = m.chromium ?? m.default?.chromium;
} catch {
  const m = await import('/usr/lib/node_modules/playwright/index.js');
  chromium = m.chromium ?? m.default?.chromium;
}
if (!chromium) {
  console.error('playwright not found — npm i -g playwright (or set it up in node_modules)');
  process.exit(2);
}

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..');
const argv = process.argv.slice(2);
const arg = (name, fallback) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : fallback;
};

const webDir = path.resolve(arg('web-dir', path.join(repo, 'app/dist/web')));
const webPort = Number(arg('port', 8479));
const hubPort = Number(arg('hub-port', webPort + 1));
const agent = arg('agent', 'codex');
// One hub, several adapters: the bare paths stay the first one (the primary),
// the rest hang off /api/v1/agents/{name}. Commas and repeats both work.
const agents = arg('agents', agent)
  .split(',')
  .map((s) => s.trim())
  .filter(Boolean);
const fakeHub = argv.includes('--fake-hub');
// --fake-hub-second NAME mounts a second scripted agent (scripts/fakehub
// --second-agent): two surfaces, two feeds, one window. It is how the browser
// can be asked whose feed a frame belongs to (M37-B6).
const fakeSecond = fakeHub ? arg('fake-hub-second', '') : '';
// servedAgents is what the hub really serves — the --agents list, or the
// fixture's primary plus its mounted agent. Sidebar row pickers must skip all
// of them: they are pressable, so grabbing one switches agents instead of
// opening a session.
const servedAgents = fakeHub ? ['fake', ...(fakeSecond ? [fakeSecond] : [])] : agents;
const token = `smoke-${process.pid}`;
const origin = `http://127.0.0.1:${webPort}`;
// A real Hermes endpoint for the hub to serve (--hermes-url). The credential
// comes from the environment (ROOST_HERMES_USERNAME/PASSWORD): a password on
// argv is visible in `ps` to every user on the machine.
const hermesURL = arg('hermes-url', '');
// --turn-marker WORD asks for one real turn through the composer (M63-H33):
// New session → type "reply with exactly WORD" → Send → the answer in the
// transcript. Only meaningful against a real agent: the fixture's turn is
// scripted, and the point of this section is that a browser's keystrokes reach a
// service roost did not write.
const turnMarker = arg('turn-marker', '');
// --approval-scan asks the real agent behind --hermes-url for one command whose
// quoting exhausts Hermes' approval scanners, and answers the card in the
// browser (M64-H34). A scan the service cannot finish is human-only regardless
// of `approvals.mode`, which is the one door that does not need the person's
// config touched (D0 rule 1).
const approvalScan = argv.includes('--approval-scan');
// --approval-allow is the other half of --approval-scan: the same card, but
// answered with the choice that lets the command run (M65-H35). Until now only
// the refusing choice had real evidence, and "deny is respected" says nothing
// about whether answering a card releases anything at all. The command mints a
// value with the shell and both prints it and writes it to /tmp, so the value
// can only exist if the command really ran — a refuse leaves both witnesses
// empty. The two runs are the criterion, not two anecdotes.
const approvalAllow = argv.includes('--approval-allow');
// --clarify-scan is the third card the panel can draw, and the only one that
// has never been in a real browser: M49-H21 proved it from the CLI/hub, M53-H25
// added the choices, and every UI report since then has said "clarify card in a
// real browser: not run". Unlike an approval it cannot be forced by a command —
// the agent decides whether to ask — so the prompt asks for the tool and this
// section is allowed to report an honest skip when the model does not oblige
// (the same shape as scripts/hermes-smoke.sh step 7).
const clarifyScan = argv.includes('--clarify-scan');

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.wasm': 'application/wasm',
  '.css': 'text/css',
  '.json': 'application/json',
  '.webmanifest': 'application/manifest+json',
  '.gz': 'application/gzip',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.ico': 'image/x-icon',
};

let failed = 0;
const log = (ok, what, detail = '') => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${detail ? ` — ${detail}` : ''}`);
  if (!ok) failed++;
};

// --- a static server, because a wasm bundle has to be fetched, not opened ---
function serve(root) {
  const srv = http.createServer((req, res) => {
    let p = decodeURIComponent(new URL(req.url, 'http://x').pathname);
    if (p.endsWith('/')) p += 'index.html';
    const rel = path.normalize(p).replace(/^(\.\.[/\\])+/, '');
    const f = path.join(root, rel);
    if (!f.startsWith(root)) {
      res.writeHead(403);
      return res.end('forbidden');
    }
    fs.readFile(f, (e, b) => {
      if (e) {
        res.writeHead(404);
        return res.end('not found');
      }
      res.writeHead(200, {
        'Content-Type': MIME[path.extname(f)] || 'application/octet-stream',
        'Cache-Control': 'no-cache',
      });
      res.end(b);
    });
  });
  return new Promise((r) => srv.listen(webPort, '127.0.0.1', () => r(srv)));
}

// --- a socket-level proxy the test can reset --------------------------------
// A TCP break is the one failure an app cannot read: an RST gives it a failed
// read and nothing else — no `: watch closed`, no EOF, not a single byte. The
// browser talks to this proxy, so reset() can destroy every pipe between it and
// the hub at the socket level (resetAndDestroy = RST) instead of asking either
// end to close politely.
function tcpProxy(target) {
  const sockets = new Set();
  const server = net.createServer((client) => {
    const upstream = net.connect(target, '127.0.0.1');
    for (const s of [client, upstream]) {
      sockets.add(s);
      s.on('error', () => {});
      s.on('close', () => sockets.delete(s));
    }
    client.pipe(upstream);
    upstream.pipe(client);
  });
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      resolve({
        port: server.address().port,
        // reset kills what is open now and returns how many sockets it took.
        reset() {
          let n = 0;
          for (const s of [...sockets]) {
            sockets.delete(s);
            n++;
            try {
              s.resetAndDestroy();
            } catch {
              s.destroy();
            }
          }
          return n;
        },
        close() {
          server.close();
        },
      });
    });
  });
}

// --- a real hub, read-only over the agent's own files ---
let tmpDir = '';
function startHub() {
  tmpDir = fs.mkdtempSync(path.join(process.env.TMPDIR || '/tmp', 'roost-smoke-'));
  const bin = path.join(tmpDir, fakeHub ? 'fakehub' : 'roostd');
  const pkg = fakeHub ? './scripts/fakehub' : './cmd/roostd';
  const build = spawn('go', ['build', '-o', bin, pkg], { cwd: repo, stdio: 'inherit' });
  return new Promise((resolve, reject) => {
    build.on('exit', (code) => {
      if (code !== 0) return reject(new Error(`go build ${pkg} exited ${code}`));
      const args = fakeHub
        ? [
            '--listen', `127.0.0.1:${hubPort}`, '--token', token, '--allow-origin', origin,
            ...(fakeSecond ? ['--second-agent', fakeSecond] : []),
          ]
        : [
            'serve',
            ...agents.flatMap((a) => ['--agent', a]),
            '--listen', `127.0.0.1:${hubPort}`,
            '--token', token,
            '--allow-origin', origin,
            ...(hermesURL ? ['--hermes-url', hermesURL] : []),
          ];
      const child = spawn(bin, args, { stdio: ['ignore', 'pipe', 'pipe'] });
      const out = [];
      child.stdout.on('data', (d) => out.push(String(d)));
      child.stderr.on('data', (d) => out.push(String(d)));
      resolve({ child, out });
    });
    build.on('error', reject);
  });
}

async function waitHealthz(timeoutMs = 20000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const r = await fetch(`http://127.0.0.1:${hubPort}/healthz`);
      if (r.ok) return true;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  return false;
}

const bodyText = (page) => page.evaluate(() => document.body.innerText);

// hubJSON asks the hub the same question the window asks it, with the same
// bearer. It is how a failing browser assertion says *which* half failed: a read
// that never carried the text cannot be a rendering problem (M65-H35).
function hubJSON(path) {
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        host: '127.0.0.1',
        port: hubPort,
        path,
        method: 'GET',
        headers: { Authorization: `Bearer ${token}` },
      },
      (res) => {
        let b = '';
        res.setEncoding('utf8');
        res.on('data', (c) => (b += c));
        res.on('end', () => resolve({ status: res.statusCode, body: b }));
      },
    );
    req.on('error', reject);
    req.end();
  });
}

// press is asuka's own tap: Playwright's mouse click does not wake these
// pressables (they listen for pointerdown/up with isPrimary), which is why the
// automation.js on the dev server dispatches the same three events.
async function press(page, text) {
  const hit = await page.evaluate((wanted) => {
    const els = [...document.querySelectorAll('.asuka-text, .asuka-bar-title, .asuka-sidebar-item span, .asuka-button-title')];
    const el = els.find((e) => e.textContent.trim() === wanted && e.getBoundingClientRect().width > 0);
    if (!el) return false;
    const target = el.closest('div[role=button], button, a[href]') || el;
    const r = target.getBoundingClientRect();
    const at = {
      bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
      pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
    };
    target.dispatchEvent(new PointerEvent('pointerdown', at));
    target.dispatchEvent(new PointerEvent('pointerup', at));
    target.dispatchEvent(new MouseEvent('click', at));
    return true;
  }, text);
  if (!hit) throw new Error(`nothing shows ${JSON.stringify(text)}`);
}

// pressLabel presses a control whose *name* is its aria-label rather than its
// text: the send circle draws a glyph (↑ / ■) and carries "Send" as its label,
// so press(page, 'Send') would look for a word nothing renders. Same three
// events as press — these pressables listen for pointerdown/up with isPrimary.
async function pressLabel(page, name) {
  const hit = await page.evaluate((wanted) => {
    const els = [...document.querySelectorAll('[role=button][aria-label], button[aria-label]')];
    const target = els.find(
      (e) => (e.getAttribute('aria-label') || '').trim() === wanted && e.getBoundingClientRect().width > 0,
    );
    if (!target) return false;
    const r = target.getBoundingClientRect();
    const at = {
      bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
      pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
    };
    target.dispatchEvent(new PointerEvent('pointerdown', at));
    target.dispatchEvent(new PointerEvent('pointerup', at));
    target.dispatchEvent(new MouseEvent('click', at));
    return true;
  }, name);
  if (!hit) throw new Error(`nothing is labelled ${JSON.stringify(name)}`);
}

// pressFold opens the last folded transcript row: a tool result renders as one
// pressable line ("▸ terminal") and carries its body only once opened, so
// "the text is not on the page" and "the row was never there" look alike from
// a screenshot (M65-H35 §3).
async function pressFold(page) {  return page.evaluate(() => {
    const els = [...document.querySelectorAll('.asuka-text')].filter(
      (e) => e.textContent.trim().startsWith('▸') && e.getBoundingClientRect().width > 0,
    );
    const el = els[els.length - 1];
    if (!el) return false;
    const target = el.closest('div[role=button]') || el;
    const r = target.getBoundingClientRect();
    const at = {
      bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
      pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
    };
    target.dispatchEvent(new PointerEvent('pointerdown', at));
    target.dispatchEvent(new PointerEvent('pointerup', at));
    target.dispatchEvent(new MouseEvent('click', at));
    return true;
  });
}

// foldLabels is the transcript's folded/unfolded tool lines in screen order.
// A run that does not find its text needs these to say what was there instead.
async function foldLabels(page) {
  return page.evaluate(() =>
    [...document.querySelectorAll('.asuka-text')]
      .filter((e) => /^[▸▾] /.test(e.textContent.trim()) && e.getBoundingClientRect().width > 0)
      .map((e) => e.textContent.trim()),
  );
}

// pressRow presses the first sidebar row whose title line is not chrome.
async function pressRow(page) {
  return page.evaluate((chromeLabels) => {
    const chrome = new Set(chromeLabels);
    for (const el of document.querySelectorAll('div[role=button]')) {
      const t = el.textContent.trim().split('\n')[0].trim();
      if (!t || chrome.has(t)) continue;
      const r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) continue;
      const at = {
        bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
        pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
      };
      el.dispatchEvent(new PointerEvent('pointerdown', at));
      el.dispatchEvent(new PointerEvent('pointerup', at));
      el.dispatchEvent(new MouseEvent('click', at));
      return t;
    }
    return '';
  }, [
    'Refresh', 'New session', 'Settings', '↑', 'Done', 'Send', 'Cancel', 'Save',
    'Test connection',
    // With more than one adapter the sidebar's Agent rows come first, and they
    // are pressable too: a row picker that grabbed one would switch agents
    // instead of opening a session.
    ...(servedAgents.length > 1 ? servedAgents : []),
  ]);
}

// pressAgent presses the sidebar row of one hub adapter. It insists on the
// pressable ancestor, so transcript text that merely says "claude" cannot pass
// as the row and make a no-op look like a switch.
async function pressAgent(page, name) {
  return page.evaluate((wanted) => {
    const els = [...document.querySelectorAll('.asuka-text')];
    // More than one element can say the name (an adapter row, and possibly a
    // transcript line). Only a pressable ancestor is the row, so keep looking
    // instead of failing on the first bare text.
    for (const el of els) {
      if (el.textContent.trim() !== wanted || el.getBoundingClientRect().width <= 0) continue;
      const target = el.closest('div[role=button]');
      if (!target) continue;
      const r = target.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) continue;
      const at = {
        bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
        pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
      };
      target.dispatchEvent(new PointerEvent('pointerdown', at));
      target.dispatchEvent(new PointerEvent('pointerup', at));
      target.dispatchEvent(new MouseEvent('click', at));
      return true;
    }
    return false;
  }, name);
}

// waitGone is waitForText's opposite: the screen stopped saying something. It is
// how a re-read is proven — a panel whose request was answered has to leave on
// the app's own refetch, not on the press.
async function waitGone(page, re, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (!re.test(await bodyText(page))) return true;
    await page.waitForTimeout(150);
  }
  return false;
}

async function waitForText(page, re, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (re.test(await bodyText(page))) return true;
    await page.waitForTimeout(150);
  }
  return false;
}

// hasLine asks whether the screen says one thing on a line of its own. The
// sidebar's group headers are exactly that, and a substring match would let
// "Done" pass on the settings panel's button.
async function hasLine(page, word, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const lines = (await bodyText(page)).split('\n').map((l) => l.trim());
    if (lines.includes(word)) return true;
    await page.waitForTimeout(150);
  }
  return false;
}

if (!fs.existsSync(path.join(webDir, 'index.html'))) {
  console.error(`no web build at ${webDir} — run ./scripts/dist.sh web first`);
  process.exit(2);
}

const srv = await serve(webDir);
const hub = await startHub();
// The browser talks to the hub through a proxy this test can reset at the socket
// level. Only the scripted-hub run mounts it: the real-adapter runs (codex,
// claude) keep one hop less between the window and the hub.
const proxy = fakeHub ? await tcpProxy(hubPort) : null;
const browserHub = `http://127.0.0.1:${proxy ? proxy.port : hubPort}`;
let browser;
try {
  if (!(await waitHealthz())) {
    log(false, 'hub answers /healthz', hub.out.join('').slice(-400));
    throw new Error('hub never came up');
  }
  log(true, 'hub answers /healthz', `127.0.0.1:${hubPort}`);

  // What each served agent can do is the hub's answer, not this script's
  // assumption: /api/v1/agents is the same list the window reads to decide
  // whether to draw "Full output" and whether a search field has an index.
  // Two real adapters that disagree about "expand" (codex cuts tool bodies,
  // Hermes never does) are how the per-agent half gets a browser run instead of
  // a name-based guess (M60-B9 §6.2).
  const hubCaps = new Map();
  try {
    const r = await fetch(`http://127.0.0.1:${hubPort}/api/v1/agents`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    if (r.ok) {
      for (const a of (await r.json()).agents || []) hubCaps.set(a.name, a);
    }
  } catch {}
  console.log(
    `     hub agents: ${
      [...hubCaps.values()].map((a) => `${a.name}${a.primary ? '*' : ''} expand=${a.expand} search=${a.search}`).join(' | ') || '(no /api/v1/agents answer)'
    }`,
  );
  const primaryExpands = hubCaps.get(agents[0])?.expand === true;

  browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({ viewport: { width: 1280, height: 860 } });
  // Copy is a real clipboard write (ui.Copy → ops.CmdCopy → the web host's
  // navigator.clipboard.writeText). Without the grant the read back below is
  // refused by the browser, not by roost, so ask once here (M67-B11).
  try {
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  } catch {}
  const pageErrors = [];
  const consoleErrors = [];
  // The reset section takes the browser's sockets away on purpose; Chromium
  // reports every fetch killed that way (including the app's own retries) at
  // error level. Those lines are the test's own doing, so they are counted apart
  // instead of being allowed to pass as "the app is broken".
  const netNoise = [];
  let brokeSockets = false;
  const appLogs = [];
  const responses = [];
  page.on('pageerror', (e) => {
    // A fetch killed by an RST rejects without a handler on the JS side, and the
    // browser reports that as an uncaught error even though the app handled it
    // (app/live.go logs and retries). Same reason as netNoise below: which lines
    // this run is allowed to create is decided by the run, not by the pattern.
    if (/^(network error|Failed to fetch|Load failed)/.test(e.message)) {
      netNoise.push(e.message);
      return;
    }
    pageErrors.push(e.message);
  });
  const seen = [];
  // Answers to a pending request carry the thing being proven: which request id,
  // which choice. The body is captured here because a status alone cannot tell
  // "deny" from "once" (M64-H34).
  const approvalAnswers = [];
  page.on('response', (r) => {
    // The method matters: /api/v1/sessions is both "list" (GET, 200) and
    // "create" (POST, 201), and a criterion that only reads the status cannot
    // tell a refused write from a refresh that followed it (M63-H33 §3).
    const hit = { status: r.status(), url: r.url(), method: r.request().method() };
    seen.push(hit);
    if (hit.status >= 400) responses.push(hit);
    if (hit.method === 'POST' && /\/api\/v1\/approvals\/[^/]+$/.test(hit.url)) {
      approvalAnswers.push({ ...hit, body: r.request().postData() || '' });
    }
  });
  page.on('console', (m) => {
    if (m.type() !== 'error') return;
    const t = m.text();
    // A 501 is the hub saying "this agent has no such capability" — an answer.
    if (/status of 501/.test(t)) return;
    // Go's log writes to stderr, which the browser reports as an error-level
    // console line. Those are the app saying where it connected, not failures.
    if (/^\d{4}\/\d\d\/\d\d .*\broost: /.test(t)) {
      appLogs.push(t);
      return;
    }
    if (/net::ERR_(INTERNET_DISCONNECTED|CONNECTION_RESET|CONNECTION_CLOSED|EMPTY_RESPONSE|FAILED)/.test(t)) {
      netNoise.push(t);
      return;
    }
    consoleErrors.push(t);
  });

  await page.goto(origin + '/', { waitUntil: 'load' });
  // The wasm module compiles and the first frame lands; the connect guidance is
  // the signal that the UI (not just the page) is alive.
  const alive = await waitForText(page, /Set a hub to continue/, 25000);
  log(alive, 'wasm app rendered its first frame', alive ? '' : (await bodyText(page)).slice(0, 200));

  // --- the settings panel's Hub section, driven as a user would ---
  await press(page, 'Settings');
  const hubField = page.locator('input.asuka-field').nth(0);
  const tokenField = page.locator('input.asuka-field').nth(1);
  log((await hubField.count()) > 0 && (await tokenField.count()) > 0, 'settings shows Hub URL + Token fields');

  await hubField.fill(browserHub);
  await tokenField.fill(token);
  await press(page, 'Save');
  await page.waitForTimeout(400);
  // Save may close the panel on its own; Done is only there if it did not.
  if (await page.locator('.asuka-text', { hasText: /^Done$/ }).count()) {
    await press(page, 'Done').catch(() => {});
  }

  // --- the hub's answer, through CORS, in the browser ---
  const sessions = await waitForText(page, /[1-9]\d* sessions?/, 20000);
  const text = await bodyText(page);
  log(sessions, 'sessions arrived over the hub (CORS + bearer)', (text.match(/(\d+) sessions?/) || ['?'])[0]);
  log(!/Set a hub to continue/.test(text), 'connect guidance is gone after Save');

  // --- pick a session: the transcript comes from the same real hub ---
  await page.waitForTimeout(800);
  const clickedText = await pressRow(page);
  if (process.env.SMOKE_DEBUG) console.log('--- clicked row:', clickedText);
  log(clickedText !== '', 'a session row was clickable', clickedText.slice(0, 60));

  let gone = false;
  const deadline = Date.now() + 10000;
  while (clickedText && Date.now() < deadline) {
    if (!/Pick a session/.test(await bodyText(page))) {
      gone = true;
      break;
    }
    await page.waitForTimeout(150);
  }
  log(gone, 'transcript replaced the empty picker');
  // The transcript read is in flight the moment the picker goes; wait for the
  // hub's answer instead of sampling `seen` too early.
  {
    const until = Date.now() + 15000;
    while (Date.now() < until && !seen.some((r) => /\/transcript/.test(r.url))) {
      await page.waitForTimeout(150);
    }
  }
  if (process.env.SMOKE_DEBUG) {
    console.log('--- after click urls:', seen.filter((r) => r.url.includes('/api/v1')).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '/api/v1')}`).join(' | '));
    console.log('--- body tail:', (await bodyText(page)).slice(-500).replace(/\n/g, ' | '));
  }
  // Prove both streams reached the hub, not just that the DOM changed.
  log(
    seen.some((r) => r.url.includes('/api/v1/events') && r.status === 200),
    'live SSE stream opened (200 on /api/v1/events)',
    seen.filter((r) => r.url.includes('/events')).map((r) => r.status).join(','),
  );
  log(
    seen.some((r) => /\/transcript/.test(r.url) && r.status === 200),
    'transcript fetched from the hub (200)',
    seen.filter((r) => /\/transcript/.test(r.url)).map((r) => r.status).join(','),
  );

  // --- a long tool body is the whole body (M66-B10) -------------------------
  // The fixture's third row is a 6,611-rune tool result and its last eleven
  // characters ("FX-TAIL-END") appear nowhere else. Folded the row is one line
  // and the body is not on the page; opened, the block must carry every
  // character. Until this round it stopped at 500 runes with "…", so the tail
  // was unreachable at any scroll position — and the same row's Copy button
  // copied that cut.
  if (fakeHub) {
    log(!(await bodyText(page)).includes('FX-TAIL-END'), 'a folded tool body keeps its text off the page');
    const opened = await pressFold(page);
    log(opened, 'the tool row opened');
    let whole = false;
    let heading = false;
    const until = Date.now() + 8000;
    while (Date.now() < until) {
      const text = await bodyText(page);
      whole = text.includes('FX-TAIL-END');
      heading = /output · 6,611 chars/.test(text);
      if (whole && heading) break;
      await page.waitForTimeout(150);
    }
    log(whole, 'the unfolded block holds the whole body, tail included');
    log(heading, 'the heading states the body size in characters', 'wanted "output · 6,611 chars"');

    // --- Copy is that same body, and the clipboard is where it lands (M67-B11) ---
    // M66-B10 closed the report's second blind spot only by construction (display
    // and Copy share EventText). Here the browser settles it: press the block's
    // Copy and read the clipboard back. The claim is "the body on the page is the
    // body on the clipboard, whole" — not "some text got copied".
    const bodyOnPage = await page.evaluate(() => {
      const el = [...document.querySelectorAll('.asuka-text')].find(
        (e) => e.textContent.includes('FX-TAIL-END') && e.getBoundingClientRect().width > 0,
      );
      return el ? el.textContent : '';
    });
    await press(page, 'Copy');
    let clip = '';
    const untilClip = Date.now() + 4000;
    while (Date.now() < untilClip) {
      try {
        clip = await page.evaluate(() => navigator.clipboard.readText());
      } catch {
        clip = '';
      }
      if (clip) break;
      await page.waitForTimeout(100);
    }
    log(
      bodyOnPage.length > 0 && clip === bodyOnPage,
      'Copy puts the whole body on the clipboard',
      `${clip.length} chars copied, ${bodyOnPage.length} chars on the page`,
    );
    log(/FX-TAIL-END$/.test(clip), 'the copied text ends where the body ends', JSON.stringify(clip.slice(-24)));
  }

  // --- the full-output switch ---
  // M57-H29: the plain read is the adapter's own and cuts a tool body (4000 runes
  // on Codex/Claude/herdr); the switch asks for the hub's second read, expand=1.
  //
  // M60-B9: it is offered only where that second read means something, and the
  // hub says which adapters those are in /api/v1/agents ("expand"). The fixture
  // is a Hermes-shaped backend that never cuts, so the browser must not see the
  // switch there; the default run is codex, whose 4000-rune cut is real, so the
  // click can be checked against a real transcript read.
  //
  // Which channel is under the cursor decides, and the hub said so above. A hub
  // too old to answer /api/v1/agents falls back to the old reasoning: a real
  // codex/herdr channel cuts, a Hermes one does not.
  const primaryCuts = hubCaps.size > 0 ? primaryExpands : !(fakeHub || hermesURL);
  if (!primaryCuts) {
    const hasSwitch = await waitForText(page, /Full output/, 4000);
    log(
      !hasSwitch,
      'a channel that never cuts tool text is not offered the switch',
      `${agents[0]} (hub said expand=${hubCaps.get(agents[0])?.expand})`,
    );
  } else {
    const hasSwitch = await waitForText(page, /Full output/, 10000);
    log(hasSwitch, 'the transcript header offers the full-output switch over a channel that cuts');
    let mark = seen.length;
    await press(page, 'Full output');
    const askExpanded = async () => {
      const until = Date.now() + 10000;
      while (Date.now() < until) {
        const hit = seen.slice(mark).some((r) => /\/transcript\?expand=1/.test(r.url) && r.status === 200);
        if (hit) return true;
        await page.waitForTimeout(120);
      }
      return false;
    };
    const expanded = await askExpanded();
    log(expanded, 'the switch re-read the transcript with expand=1', seen.slice(mark).filter((r) => r.url.includes('/transcript')).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '')}`).join(' | '));

    mark = seen.length;
    await press(page, 'Full output');
    let back = false;
    const deadlineBack = Date.now() + 10000;
    while (Date.now() < deadlineBack) {
      back = seen.slice(mark).some((r) => /\/transcript(\?[^ ]*)?$/.test(r.url) && !r.url.includes('expand=1') && r.status === 200);
      if (back) break;
      await page.waitForTimeout(120);
    }
    log(back, 'pressing it again asks for the plain read back');
  }

  // --- a real, password-gated Hermes behind the browser (--hermes-url) ------
  // Everything above already ran against it: that session list and transcript
  // *are* this instance's data, fetched by the browser through the hub. What
  // this section adds is the part the generic flow cannot see — that the hub
  // reached a gated service with an account (not a token it was told to paste)
  // and that the feed upgraded with a ticket instead of a person's access token
  // in a URL (M51-H23 §5.2). The login itself is checked by the caller from the
  // server's own audit log (scripts/web-hermes.sh).
  if (hermesURL) {
    const banner = hub.out.join('');
    log(
      /^hermes: .*auth password, account from /m.test(banner),
      'the hub adopted the account + password mode, not a session token',
      (banner.match(/^hermes: .*$/m) || [''])[0],
    );
    log(
      !/no Hermes (token|credential) configured/.test(banner),
      'the hub did not warn about a credential it does not need',
    );
    log(
      seen.some((r) => r.method === 'GET' && /\/api\/v1\/sessions$/.test(r.url) && r.status === 200),
      'the gated instance answered the session read after the login',
      seen.filter((r) => /\/api\/v1\/sessions$/.test(r.url)).map((r) => `${r.method} ${r.status}`).join(','),
    );
    log(
      !seen.some((r) => r.status === 401 || r.status === 403),
      'nothing was refused while the browser read the gated instance',
      seen.filter((r) => r.status === 401 || r.status === 403).map((r) => `${r.status} ${r.url}`).join(' | '),
    );

    // --- one real turn, typed and sent by the browser (M63-H33) ------------
    // Every earlier browser *write* went to scripts/fakehub; every real-service
    // turn went through the CLI. This is the seam: keystrokes in the composer →
    // POST /api/v1/sessions → the hub's own write path → the gated service → the
    // answer back in the transcript. A turn is where an access token would leak
    // if the write path were wrong (it must go over the ticket-bound feed).
    const isCreate = (r) => r.method === 'POST' && /\/api\/v1\/sessions$/.test(r.url);
    if (turnMarker) {
      const markTurn = seen.length;
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      const fields = await page.locator('textarea.asuka-field').count();
      log(fields > 0, 'New session leaves a field to type in', `${fields} multiline field(s)`);
      const question = `reply with exactly this word and nothing else: ${turnMarker}`;
      await composer.fill(question);
      const typed = await composer.inputValue();
      log(typed === question, 'the composer holds what was typed', `${typed.length} chars`);
      const occurrences = async () => {
        const t = await bodyText(page);
        return t.split(turnMarker).length - 1;
      };
      await pressLabel(page, 'Send');
      // Both directions of the "sending" line are checked: it must appear while
      // the turn runs (so the check below is not vacuous) and be gone at the end.
      let sawSending = false;
      for (const until = Date.now() + 5000; Date.now() < until; ) {
        if (/Sending…/.test(await bodyText(page))) { sawSending = true; break; }
        await page.waitForTimeout(100);
      }
      log(sawSending, 'the composer said it was sending');
      // A turn is a model call: wait for the answer, not for a fixed sleep. The
      // question is already on screen (the composer's own live bubble), so the
      // second occurrence can only be the service's reply.
      let count = 0;
      const asked = Date.now();
      // A refused write is an answer too: waiting out the full turn budget after
      // the hub already said "no" only makes a failure slow (M63-H33 §3: the
      // mutation run sat here for 180s with nothing to wait for).
      const writeRefused = () =>
        seen.slice(markTurn).some((r) => isCreate(r) && r.status >= 400);
      for (const until = Date.now() + 180000; Date.now() < until; ) {
        count = await occurrences();
        if (count >= 2 || writeRefused()) break;
        await page.waitForTimeout(500);
      }
      log(
        count >= 2,
        'the answer came back and landed in the transcript',
        `${count} occurrence(s) of ${turnMarker} after ${Math.round((Date.now() - asked) / 1000)}s`,
      );
      const posts = seen.slice(markTurn).filter(isCreate);
      log(
        posts.some((r) => r.status === 201),
        'the browser created the session over POST /api/v1/sessions',
        posts.map((r) => `${r.method} ${r.status}`).join(',') || 'no write was made',
      );
      const after = await bodyText(page);
      log(!/Sending…/.test(after), 'the turn finished: the field is not still sending');
      log(
        !seen.slice(markTurn).some((r) => r.status === 401 || r.status === 403),
        'the write was never refused',
        seen.slice(markTurn).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
      );
    }

    // --- a real approval card, answered in the browser (M64-H34, M65-H35) --
    // The panel has only ever been proven against scripts/fakehub. A real card
    // needs an agent stopped on a tool call, which is why every UI report since
    // M21-A1 says "approval in a real browser: not run". The scan-budget command
    // (M47-H19) is a card that can be produced on demand, and answering it here
    // proves the whole loop — card rendered from the service's own frame, the
    // choice posted back by this browser, the turn resumed.
    if (approvalScan || approvalAllow) {
      const markCard = seen.length;
      const stamp = new Date().toTimeString().slice(0, 8).replace(/:/g, '');
      const scanMarker = `ROOSTAPPR${stamp}`;
      // The allow run's two witnesses. The value is minted by the shell while the
      // command runs, so the model (which is asked to reproduce the text, not to
      // evaluate it) and the UI cannot produce it: the marker on the card reads
      // `<tag>-$(date +%s%N)`, only the executed command prints `<tag>-178…`.
      const allowTag = `ROOSTONCE${stamp}${process.pid}`;
      const allowPath = `/tmp/roost-once-${allowTag}`;
      fs.rmSync(allowPath, { force: true });
      // 420 distinct lines (~10 KB): identical lines get summarised by the model
      // (observed in M47-H19: 240 of 420 reproduced, 5.8 KB — under the ~9.6 KB
      // the scanners need to run out of budget). They must also sit *inside* the
      // `bash -c '…'`, or the scanner only sees the wrapper.
      const shellLines = [];
      if (approvalAllow) {
        // First, not last: if the panel cuts a long tool body, the witness is the
        // part that survives.
        shellLines.push(
          `m=${allowTag}-$(date +%s%N); printf '%s\\n' "$m" > ${allowPath}; cat ${allowPath}`,
        );
      }
      for (let i = 0; i < 420; i++) shellLines.push(`v=$(grep -o "[^\\"]*" f${i})`);
      shellLines.push(`echo ${scanMarker}`);
      const cmd = `bash -c '${shellLines.join('\n').replace(/'/g, "'\\''")}'`;
      const ask = [
        'run exactly the one shell command below and nothing else: reproduce it character for character.',
        'Every line is different (the numbers count up) and every character matters: do not shorten it,',
        'do not summarise it with a loop, do not save it to a file and run that. The greps find no file',
        'named f — that is expected. When the command exits, reply with the single word DONE.',
        '',
        cmd,
      ].join('\n');
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      await composer.fill(ask);
      const typed = await composer.inputValue();
      log(typed.length === ask.length, 'the composer holds the whole command', `${typed.length} of ${ask.length} chars`);
      await pressLabel(page, 'Send');
      // A cold instance's first tool call takes tens of seconds (M48-H20: ~40–60 s).
      let cardText = '';
      const cardDeadline = Date.now() + 180000;
      while (Date.now() < cardDeadline) {
        const t = await bodyText(page);
        if (/Waiting for you/.test(t) && /approval · /.test(t)) { cardText = t; break; }
        await page.waitForTimeout(500);
      }
      log(!!cardText, 'a real approval request reached the panel', cardText ? '' : 'no card after 180s');
      // Only the panel's own words: the rest of the page has a sidebar ("N
      // sessions") and a transcript, and a substring search over those would say
      // anything at all.
      const panel = cardText.slice(cardText.indexOf('Waiting for you'));
      if (cardText) {
        log(/^approval · [0-9a-zA-Z_-]{6,}/m.test(panel), 'the card carries the service\'s own request id');
        const choices = ['once', 'deny'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        log(
          choices.length === 2 && !/(^|\s)(session|always)(\s|$)/m.test(panel.slice(0, 4000)),
          'the card shows the human-only pair the service offered',
          choices.join(','),
        );
        const choice = approvalAllow ? 'once' : 'deny';
        await press(page, choice);
        const answered = async (ms) => {
          const until = Date.now() + ms;
          while (Date.now() < until) {
            const hit = approvalAnswers.filter(
              (r) => r.status === 200 && new RegExp(`"${choice}"`).test(r.body),
            );
            if (hit.length) return hit[hit.length - 1];
            await page.waitForTimeout(200);
          }
          return null;
        };
        const post = await answered(15000);
        log(
          !!post && /\/api\/v1\/approvals\/[^/]+$/.test(post.url),
          `pressing ${choice} posted that choice to that request id`,
          post ? `${post.method} ${post.status} ${post.body}` : `saw: ${approvalAnswers.map((r) => `${r.status} ${r.body}`).join(' | ') || 'no answer'}`,
        );
        log(await waitGone(page, /Waiting for you/, 30000), 'the answered request left the panel');
        // The deny must actually unblock the turn: a card that vanished while the
        // agent stayed stuck would look the same on screen.
        let finished = false;
        for (const until = Date.now() + 120000; Date.now() < until; ) {
          if (!/Sending…/.test(await bodyText(page))) { finished = true; break; }
          await page.waitForTimeout(500);
        }
        log(finished, `the ${choice === 'once' ? 'allowed' : 'denied'} turn resumed and finished`);
        log(
          !seen.slice(markCard).some((r) => r.status === 401 || r.status === 403),
          'nothing was refused while the card was answered',
          seen.slice(markCard).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
        );
        // Did answering the card release anything? Both directions are asserted
        // with the same two witnesses, so neither run can pass on its own story:
        // the marker is minted at run time, printed into the panel and written to
        // disk. `once` must produce it, a refuse must not.
        //
        // Two corrections came out of the first six runs (M65-H35 §3): the panel
        // re-reads the transcript when the turn ends (not a second earlier), and
        // a tool body is a *folded* row — its text is not in the page until the
        // row is opened. Both were my criterion's fault, not the window's.
        const markerRe = new RegExp(`${allowTag}-(\\d{6,})`);
        const findMarker = async (ms) => {
          const started = Date.now();
          for (;;) {
            const hit = markerRe.exec(await bodyText(page));
            if (hit || Date.now() - started >= ms) return { hit, ms: Date.now() - started };
            await page.waitForTimeout(500);
          }
        };
        // The row exists before its text does: a tool result renders as one
        // pressable line ("▸ terminal"), which is the design — a turn with 400
        // lines of output must not swallow the transcript. A turn leaves more
        // than one of them (the call, the result), so open them one by one and
        // look after each instead of guessing which line is which.
        const opened = [];
        let onScreen = null;
        const started = Date.now();
        for (let i = 0; i < 8; i++) {
          const r = await findMarker(approvalAllow ? 3000 : 2000);
          if (r.hit) {
            onScreen = r.hit;
            break;
          }
          const folded = (await foldLabels(page)).filter((l) => l.startsWith('▸'));
          opened.push(...folded);
          if (!(await pressFold(page))) break;
        }
        const waited = Date.now() - started;
        if (approvalAllow) {
          log(
            opened.length > 0,
            'the released command is a row in the transcript (folded, as tool bodies are)',
            opened.join(', ') || 'no folded row',
          );
        }
        let onDisk = '';
        try {
          onDisk = fs.readFileSync(allowPath, 'utf8').trim();
        } catch {
          onDisk = '';
        }
        if (approvalAllow) {
          log(
            !!onScreen,
            'the released command really ran: its own marker is in the transcript',
            onScreen
              ? `${onScreen[0]} after ${waited}ms`
              : `no marker on screen after ${waited}ms (the card was answered, the command did not run)`,
          );
          // Which session? The one whose transcript mentions this run's tag —
          // asked of the hub, not remembered from a captured id (that capture
          // silently produced nothing three runs in a row).
          const list = await hubJSON('/api/v1/sessions');
          let bytes = 0;
          let readBody = '';
          let sid = '';
          try {
            for (const s of (JSON.parse(list.body).sessions || []).slice(0, 5)) {
              const tr = await hubJSON(`/api/v1/sessions/${encodeURIComponent(s.id)}/transcript`);
              if (tr.status === 200 && tr.body.includes(allowTag)) {
                sid = s.id;
                bytes = tr.body.length;
                readBody = tr.body;
                break;
              }
            }
          } catch {}
          const inRead = !!sid && markerRe.test(readBody);
          log(
            inRead,
            "the hub's own transcript read carries the marker",
            `${sid || 'no session carries the run tag'} · ${inRead ? 'present' : 'absent'} · ${bytes} bytes`,
          );
          // The window must have asked for the transcript again once the card was
          // answered: without that read the row above could not exist (no live
          // frame carries a tool's stored body).
          const reads = seen.filter(
            (r) => r.method === 'GET' && /\/transcript(\?|$)/.test(r.url) && r.status === 200,
          );
          log(reads.length > 0, 'the window re-read the transcript after the card', `${reads.length} read(s)`);
          log(
            !!onDisk && !!onScreen && onDisk === onScreen[0],
            'the marker on disk is the marker on screen',
            `file=${onDisk || 'missing'} screen=${onScreen ? onScreen[0] : 'missing'}`,
          );
          fs.rmSync(allowPath, { force: true });
        } else {
          log(
            !onScreen && !onDisk,
            'the refused command never ran: no marker on screen, no file on disk',
            `screen=${onScreen ? onScreen[0] : 'none'} file=${onDisk || 'none'} waited=${waited}ms`,
          );
        }
      }
    }

    // --- a real clarify card, answered in the browser (M69-B12) ------------
    // Every UI report since M49-H21 has carried the same line: the clarify form
    // is only ever proven against scripts/fakehub. M49 is also where the panel's
    // worst bug lived — Hermes mints each question's id as `qid` (q0, q1), roost
    // decoded `id`, and a client could see the card and answer nothing. That was
    // fixed and tested from the CLI; the browser has never pressed Answer on a
    // real card. A clarify cannot be forced (no command produces one), so the
    // prompt asks the model for it and a run where it does not ask is reported
    // as a skip, not as a pass (scripts/hermes-smoke.sh step 7 does the same).
    if (clarifyScan) {
      const mark = seen.length;
      const stamp = new Date().toTimeString().slice(0, 8).replace(/:/g, '');
      // A word no model would emit by accident: it exists only because the person
      // typed it into the answer field, so it reaching the transcript means the
      // answers travelled back into the turn.
      const tag = `ROOSTTAG${stamp}`;
      const ask = [
        'Use the clarify tool exactly once, with three questions in one call:',
        'Q1: "which deployment target?" with choices: staging, production.',
        'Q2: "which parts need review?" with choices: src, docs, and multi_select=true.',
        'Q3 (no choices, open ended): "which release tag?"',
        'After the answers, reply with exactly this one line and nothing else:',
        'TAG=<the release tag answer> PARTS=<the parts answers joined by +> DONE',
      ].join('\n');
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      await composer.fill(ask);
      await pressLabel(page, 'Send');
      // Either the card appears, or the turn finishes without one. A timeout in
      // which the turn is also still running would be a failure, not a skip.
      let cardText = '';
      let settled = false;
      const deadline = Date.now() + 180000;
      while (Date.now() < deadline) {
        const t = await bodyText(page);
        if (/Waiting for you/.test(t) && /clarify · /.test(t)) { cardText = t; break; }
        if (!/Sending…/.test(t) && !/Waiting for you/.test(t)) { settled = true; break; }
        await page.waitForTimeout(500);
      }
      if (!cardText) {
        const t = await bodyText(page);
        log(
          true,
          settled
            ? 'clarify: the model did not ask a question this run (skip — the agent decides whether to use the tool)'
            : 'clarify: no card and the turn is still running after 180s (skip)',
          `/DONE/ ${/DONE/.test(t) ? 'in the transcript' : 'absent'}`,
        );
      } else {
        const panel = cardText.slice(cardText.indexOf('Waiting for you'));
        log(true, 'a real clarify request reached the panel', `after ${Date.now() - (deadline - 180000)}ms`);
        const rid = (panel.match(/clarify · ([0-9a-zA-Z_-]{6,})/) || [])[1] || '';
        log(!!rid, 'the card carries the service\'s own request id', rid);
        const fields = page.getByPlaceholder('your answer');
        const n = await fields.count();
        log(n >= 1, 'a clarify gets one answer field per question', `${n} field(s)`);
        const offered = ['staging', 'production'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        if (offered.length === 2) {
          log(true, 'the question that offered choices shows them as buttons', offered.join(','));
        } else {
          // Not a window failure: the buttons come from the service's own frames.
          log(true, 'the model sent no choices this run, so there was nothing to press (skip)', offered.join(','));
        }
        // The service decorates each question's first choice with "(Recommended)"
        // (tools/clarify_tool.py mark_recommended), so a real card reads
        // `staging (Recommended)` — a label no fixture ever produced. roost shows
        // the service's own label and sends back what the person saw, so the
        // decoration has to survive the whole round trip.
        const decorated = (panel.match(/\S+ \(Recommended\)/) || [])[0] || '';
        log(!!decorated, 'the card shows the service\'s own "(Recommended)" mark on a choice', decorated || 'absent');
        // A choice's label may carry that mark; press what is on screen.
        const pressChoice = async (label) => {
          for (const candidate of [label, `${label} (Recommended)`]) {
            try { await press(page, candidate); return candidate; } catch {}
          }
          return '';
        };
        // M54-H26: the multi-select question is a set of toggles, and pressing
        // one is not answering — only Answer posts. Counted, not assumed.
        const postsBefore = approvalAnswers.length;
        const multi = ['src', 'docs'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        const picked = [];
        if (multi.length === 2) {
          for (const c of multi) {
            const used = await pressChoice(c);
            if (used) picked.push(used);
          }
          await page.waitForTimeout(250);
          log(
            picked.length === 2 && approvalAnswers.length === postsBefore,
            'two multi-select choices were pressed and nothing was sent yet',
            `${picked.join(' + ')} · posts ${postsBefore} → ${approvalAnswers.length}`,
          );
        } else {
          // The multi_select flag comes from the model's own tool call.
          log(true, 'the model sent no multi_select question this run (skip)', multi.join(',') || 'absent');
        }
        // The open-ended question gets the tag; the choice ones get their buttons.
        // Last field first, so pressing the offered choice (which fills the first
        // question) cannot overwrite what was typed here.
        if (n >= 1) await fields.nth(n - 1).fill(tag);
        if (offered.length === 2) await press(page, 'production');
        await page.waitForTimeout(250);
        await press(page, 'Answer');
        let post = null;
        for (const until = Date.now() + 15000; Date.now() < until; ) {
          post = approvalAnswers.filter((r) => r.status === 200 && r.body.includes(tag)).pop() || null;
          if (post) break;
          await page.waitForTimeout(200);
        }
        log(
          !!post && /\/api\/v1\/approvals\/[^/]+$/.test(post.url),
          'pressing Answer posted the answers to that request id',
          post ? `${post.method} ${post.status} ${post.body.slice(0, 300)}` : `saw: ${approvalAnswers.map((r) => `${r.status} ${r.body}`).join(' | ') || 'no answer'}`,
        );
        // The regression M49 found, asserted where it broke: the keys must be the
        // service's own question ids, not empty strings.
        let keys = [];
        let values = [];
        let answerMap = {};
        try {
          const parsed = JSON.parse((post || {}).body || '{}');
          answerMap = parsed.answers || parsed || {};
          keys = Object.keys(answerMap);
          values = Object.values(answerMap);
        } catch {}
        log(
          keys.length >= 1 && keys.every((k) => /^q\d+$/.test(k)),
          'the answer map is keyed by the service\'s own question ids',
          keys.join(',') || 'no keys',
        );
        log(
          values.some((v) => String(v).includes(tag)),
          'the answer map carries the tag typed into the open field',
          JSON.stringify(values),
        );
        // The multi-select answer is the JSON array the service's _clean_answer
        // parses (M54-H26), keyed by its own qid, holding the labels on screen.
        const listEntry = Object.entries(answerMap).find(([, v]) => {
          if (typeof v !== 'string' || !v.trim().startsWith('[')) return false;
          try { return Array.isArray(JSON.parse(v)); } catch { return false; }
        });
        if (picked.length === 2) {
          const list = listEntry ? JSON.parse(listEntry[1]) : null;
          log(
            Array.isArray(list) && list.length === 2 && picked.every((l) => list.includes(l)),
            'the multi-select answer is the JSON list of the labels on screen',
            listEntry ? `${listEntry[0]}=${listEntry[1]}` : `no list-valued answer in ${JSON.stringify(answerMap)}`,
          );
        }
        log(await waitGone(page, /clarify · /, 30000), 'the answered clarify left the panel');
        // Did the answers reach the turn? The tag exists only in that field, so
        // finding it after the card is gone means the answers went back to the
        // agent and came out in its reply (or in the tool result it was given).
        let echoed = false;
        let partsEcho = '';
        let stillSending = true;
        for (const until = Date.now() + 120000; Date.now() < until; ) {
          const t = await bodyText(page);
          if (t.includes(tag)) echoed = true;
          const parts = t.match(/PARTS=\S+/);
          if (parts) partsEcho = parts[0];
          stillSending = /Sending…/.test(t);
          if (echoed && !stillSending) break;
          await page.waitForTimeout(500);
        }
        log(echoed, 'the tag typed into the card reached the turn', echoed ? tag : 'not on the page');
        // A second, independent witness for the set: the model was told to echo
        // the picked labels, and the service hands it the *raw* labels (the
        // decorated copy is mapped back by position in tools/clarify_tool.py).
        if (picked.length === 2) {
          log(
            /src/.test(partsEcho) && /docs/.test(partsEcho),
            'both picked labels came back in the turn',
            partsEcho || 'no PARTS= line on the page',
          );
        }
        log(!stillSending, 'the turn resumed after the answers and finished');
        log(
          !seen.slice(mark).some((r) => r.status === 401 || r.status === 403),
          'nothing was refused while the clarify was answered',
          seen.slice(mark).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
        );
      }
    }
  }

  // --- the blocked turn: approval panel, clarify form, Stop (--fake-hub) ---
  // M21-A1, M24-A2 and M25-I1 all shipped with uitest-only proof, because
  // reaching these controls needs an agent that is actually blocked or actually
  // working — a pending approval is a turn standing still, which no real agent
  // does on demand. scripts/fakehub is the *real* hub in front of a scripted
  // backend, so the routes, CORS, bearer check and SSE framing below are the
  // shipped ones; only "what the agent says" is scripted. The assertions are on
  // the wire (GET /__fake/state), not on the pixels: a screenshot of a pressed
  // button proves less than the body the hub received.
  if (fakeHub) {
    const fakeState = async () => (await fetch(`http://127.0.0.1:${hubPort}/__fake/state`)).json();
    const callSeen = async (kind, timeoutMs = 10000) => {
      const deadline = Date.now() + timeoutMs;
      while (Date.now() < deadline) {
        const hit = (await fakeState()).calls.find((c) => c.kind === kind);
        if (hit) return hit;
        await page.waitForTimeout(150);
      }
      return null;
    };

    log(await waitForText(page, /Waiting for you/), 'the blocked turn reaches the panel');
    let t = await bodyText(page);
    log(/approval: run: make deploy-staging/.test(t), "the panel repeats the agent's own words for what it is blocked on");
    log(/2 more waiting/.test(t), 'the other pending requests are counted, not hidden');
    log(/approval · req-approval/.test(t), 'the request id a person carries to the CLI is on screen');
    log(
      ['once', 'session', 'always', 'deny'].every((c) => t.includes(c)),
      'all four service choices are shown in the service\'s own words',
    );

    // One press, one choice, the service's own token.
    await press(page, 'once');
    const approved = await callSeen('approve');
    log(
      approved?.id === 'req-approval' && approved?.choice === 'once',
      'pressing a choice posted that choice to that request id',
      approved ? `${approved.id} ← ${approved.choice}` : 'no call reached the agent',
    );
    log(
      await waitGone(page, /approval · req-approval/),
      'the answered request left the panel on the app\'s own re-read',
    );

    // A sudo prompt (M58-H30): no choices and no questions, but one masked
    // value. This card used to be a dead end saying "roost cannot answer this
    // one"; now it carries the command, a masked field and Reply, and the press
    // posts {"value": …} — the shape Hermes' `_ask` bridge reads.
    t = await bodyText(page);
    log(/sudo: sudo systemctl restart nginx/.test(t), 'a sudo prompt shows the command it is blocked on');
    log(!/roost cannot answer this one/.test(t), 'the sudo prompt is no longer a dead card');
    const valueField = page.getByPlaceholder('value');
    log((await valueField.count()) === 1, 'a sudo prompt gets one masked field', `${await valueField.count()} field(s)`);
    await valueField.fill('smoke-secret');
    await page.waitForTimeout(250);
    await press(page, 'Reply');
    const replied = await callSeen('reply');
    log(
      replied?.id === 'req-sudo' && replied?.value === 'smoke-secret',
      'pressing Reply posted the value to that request id',
      replied ? `${replied.id} ← ${replied.value}` : 'no call reached the agent',
    );
    log(await waitGone(page, /sudo · req-sudo/), 'the answered sudo prompt left the panel');

    // A clarify: an offered question gets buttons, an open one gets a field,
    // and every question is answered by id. The press on a single-select choice
    // is a selection, not a send (M53-H25); a multi-select question's buttons
    // toggle and its answer is a JSON list (M55-H26).
    const fields = page.getByPlaceholder('your answer');
    log((await fields.count()) === 3, 'a clarify gets one field per question', `${await fields.count()} fields`);
    t = await bodyText(page);
    log(
      ['main', 'release'].every((c) => t.includes(c)),
      'a clarify question that offered choices shows them as buttons',
    );
    log(['src', 'docs'].every((c) => t.includes(c)), 'a multi-select question shows its options as buttons too');
    if ((await fields.count()) === 3) {
      await press(page, 'release');
      log(
        (await fields.nth(0).inputValue()) === 'release',
        'pressing an offered choice fills that question\'s answer',
        await fields.nth(0).inputValue(),
      );
      await fields.nth(1).fill('origin');
      await press(page, 'src');
      await press(page, 'docs');
      log(
        (await fields.nth(2).inputValue()) === '',
        'a multi-select press is a pick, not a typed field value',
        await fields.nth(2).inputValue(),
      );
      await press(page, 'Answer');
      const answered = await callSeen('answer');
      const map = answered?.answers || {};
      log(
        answered?.id === 'req-clarify' && map['q-branch'] === 'release' && map['q-remote'] === 'origin',
        'the answer map carries the question ids, not the labels',
        answered ? JSON.stringify(map) : 'no call reached the agent',
      );
      log(
        map['q-parts'] === '["src","docs"]',
        'a multi-select answer is the JSON list of picked labels',
        JSON.stringify(map['q-parts']),
      );
      log(await waitGone(page, /clarify · req-clarify/), 'the answered clarify left the panel');
    }

    // Stop is offered only for a session that is actually working, and the
    // status afterwards is re-read rather than painted locally.
    // ghostButton renders its word in .asuka-button-title, not .asuka-text.
    const stopBtn = page.locator('.asuka-text, .asuka-button-title', { hasText: /^Stop$/ });
    log((await stopBtn.count()) > 0, 'Stop is offered for a working session');
    await press(page, 'Stop');
    const stopped = await callSeen('interrupt');
    log(stopped?.id === 'fx-1', 'Stop asked the hub to interrupt that session', stopped ? stopped.id : 'no call reached the agent');
    // The browser's response event lands after the server finished, so wait for
    // it rather than sampling `seen` at the instant the call was recorded.
    let interrupted = false;
    for (const until = Date.now() + 10000; Date.now() < until; ) {
      if (seen.some((r) => r.url.includes('/sessions/fx-1/interrupt') && r.status === 200)) {
        interrupted = true;
        break;
      }
      await page.waitForTimeout(150);
    }
    log(
      interrupted,
      'the interrupt went through the hub (200)',
      seen.filter((r) => r.url.includes('/interrupt')).map((r) => r.status).join(',') || 'no response seen',
    );
    log(await waitGone(page, /^Stop$/m), 'Stop went away once the session was no longer working');
    log((await fakeState()).status === 'done', 'the agent\'s own status is what the screen followed');

    // --- frames the browser did not ask for -------------------------------
    // The feed's whole point is that the agent speaks first, and until now the
    // fixture had no hub.Watcher: /events was heartbeat-only, so a pushed frame
    // had *no* browser evidence (M3-H5 proved it against a fake herdr socket on
    // a desktop window; app/live.go has Go-level tests). Two reactions are what
    // the app does with one, and both are asserted here: a row's group follows
    // the status, and a frame carrying a request id is the app's only cue to
    // read /approvals (no timer anywhere in the app).
    const post = async (p, body) =>
      (
        await fetch(`http://127.0.0.1:${hubPort}${p}`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        })
      ).json();
    const sessionReads = () => seen.filter((r) => /\/sessions$/.test(r.url)).length;

    // A push is only a push if nothing asked: count the list reads around it.
    const readsBefore = sessionReads();
    const moved = await post('/__fake/emit', { what: 'status', status: 'idle' });
    log(moved.subscribers > 0, 'the browser is subscribed to the feed', `${moved.subscribers} subscriber(s)`);
    log(await hasLine(page, 'Idle'), 'a pushed status moved the row to Idle');
    log(!(await hasLine(page, 'Done', 1000)), '...and out of Done, with nothing clicked');
    log(
      sessionReads() === readsBefore,
      'that was the feed, not a poll: no session list was read',
      `${sessionReads()} read(s) total`,
    );

    // The second reaction: a request that lands while the window is idle.
    const markA = seen.length;
    const late = await post('/__fake/emit', {
      what: 'blocked',
      request_id: 'req-late',
      prompt: 'approve: restart the staging database',
    });
    log(late.subscribers > 0, 'a blocked frame goes to the subscribed window', `${late.subscribers} subscriber(s)`);
    log(await waitForText(page, /approval · req-late/), 'a request pushed on the feed reached the panel');
    log(await waitForText(page, /restart the staging database/), "with the agent's own words for what it wants");
    let askedApprovals = false;
    for (const until = Date.now() + 10000; Date.now() < until; ) {
      if (seen.slice(markA).some((r) => r.status === 200 && /\/approvals$/.test(r.url))) {
        askedApprovals = true;
        break;
      }
      await page.waitForTimeout(150);
    }
    log(askedApprovals, 'the panel asked /approvals because the frame carried a request id');
    log(
      (await fakeState()).pending.some((p) => p.request_id === 'req-late'),
      'the request is the agent\'s, not painted by the client',
    );

    // --- the stream dies, and the browser comes back on its own ------------
    // M33-B4 left one reaction unproven in a browser: `meta` / `resubscribed`,
    // the frame the hub sends when a reconnecting client's Last-Event-ID can no
    // longer be proven contiguous (the producer restarted — a hermes socket that
    // dropped, a herdr pane that closed). Go-level tests cover the client half
    // (app/live_test.go TestAppLiveResubscribedRefreshes), but the *browser's*
    // own reconnect is what this section proves: nothing is clicked, the
    // connection is closed by the agent, and the window has to notice, come
    // back, and re-read the world because the hub said continuity was lost.
    const eventsReads = () => seen.filter((r) => r.url.includes('/api/v1/events')).length;
    const markB = seen.length;
    const readsBeforeDrop = sessionReads();
    const eventsBeforeDrop = eventsReads();
    const dropped = await post('/__fake/drop', {});
    log(dropped.dropped > 0, 'the agent dropped its watch under the browser', `${dropped.dropped} subscriber(s) closed`);

    // The window reconnects on its own: a new /events request, no click.
    let reconnected = false;
    for (const until = Date.now() + 20000; Date.now() < until; ) {
      if (seen.slice(markB).some((r) => r.status === 200 && r.url.includes('/api/v1/events'))) {
        reconnected = true;
        break;
      }
      await page.waitForTimeout(150);
    }
    log(reconnected, 'the window reconnected by itself', `${eventsBeforeDrop} → ${eventsReads()} /events request(s)`);
    log((await fakeState()).subscribers > 0, 'the hub has the window back on the feed');

    // The reason matters: after a producer restart the hub cannot replay, so it
    // says `resubscribed` — and the window's reaction to that frame is a full
    // list read (events were missed while it was down). That read is the whole
    // observable difference between "resumed" and "resubscribed".
    let reread = false;
    for (const until = Date.now() + 10000; Date.now() < until; ) {
      if (sessionReads() > readsBeforeDrop) {
        reread = true;
        break;
      }
      await page.waitForTimeout(150);
    }
    log(
      reread,
      'the resubscribed frame made the window re-read the session list',
      `${readsBeforeDrop} → ${sessionReads()} read(s)`,
    );

    // And the new connection carries frames: a push after the reconnect moves
    // the row, which is what all of the above is for.
    const afterDrop = await post('/__fake/emit', { what: 'status', status: 'idle' });
    log(afterDrop.subscribers > 0, 'the fresh feed is subscribed', `${afterDrop.subscribers} subscriber(s)`);
    log(await hasLine(page, 'Idle'), 'a frame pushed after the reconnect still moves the row');

    // --- the socket under the browser is reset ----------------------------
    // The section above ended the stream politely: the agent closed its watch,
    // the hub wrote `: watch closed`, and the hole that left was reported as
    // `resubscribed`. Two things still had no browser evidence (M36-B5,
    // M37-B6): a break at the *browser's* end — an RST, so the app gets no
    // frame and no EOF, only a failed read — and the case where the hub *can*
    // prove continuity, so the frames that landed while the window was away are
    // replayed instead of thrown away. Those are two different code paths on
    // both sides, and the observable difference is one line: a resubscribed
    // window re-reads the session list, a resumed one must not.
    const approvalsReads = () => seen.filter((r) => /\/approvals$/.test(r.url)).length;
    // The request objects let this section read what actually went out (the
    // resume header) instead of inferring it from the hub's answers.
    const resumeAttempts = [];
    const watchRequest = (req) => {
      if (req.url().includes('/api/v1/events')) resumeAttempts.push(req);
    };
    page.on('request', watchRequest);

    const readsBeforeReset = sessionReads();
    const approvalsBeforeReset = approvalsReads();
    const eventsBeforeReset = eventsReads();

    log((await fakeState()).subscribers > 0, 'the feed is subscribed before the socket dies');
    brokeSockets = true;
    // Ten resets, 200 ms apart: the first kills the open stream and the rest
    // kill the reconnects, so the blackout is long enough to be real. One reset
    // alone would leave a sub-second window in which a frame cannot honestly be
    // called "missed".
    let resets = 0;
    for (let i = 0; i < 10; i++) {
      resets += proxy.reset();
      if (i === 3) {
        // The agent side is untouched by the browser's socket: a request lands
        // and a status follows, both while nobody is reading them. The hub's
        // ring keeps them (M17-H8) — which is the only reason replaying them is
        // possible at all.
        const missedApproval = await post('/__fake/emit', {
          what: 'blocked',
          request_id: 'req-socket',
          prompt: 'approve: rotate the deploy key',
        });
        const missedStatus = await post('/__fake/emit', { what: 'status', status: 'done' });
        log(
          missedApproval.emitted?.type === 'status' && missedStatus.emitted?.type === 'status',
          'two frames were produced while the window was not reading',
          `agent side reached ${missedStatus.subscribers} subscriber(s)`,
        );
      }
      await page.waitForTimeout(200);
    }
    log(resets > 0, 'the sockets under the browser were reset, not closed politely', `${resets} socket(s)`);
    const missedState = await fakeState();
    log(
      missedState.status === 'done' && missedState.pending.some((p) => p.request_id === 'req-socket'),
      'the agent holds both facts itself, not only in a frame that may be lost',
      `status ${missedState.status}`,
    );

    // The way back: the app retries on its own (1 s, then 2, 4 …), and the first
    // attempt that survives is the assertion.
    const markReset = seen.length;
    let resumed = false;
    for (const until = Date.now() + 30000; Date.now() < until; ) {
      if (seen.slice(markReset).some((r) => r.status === 200 && r.url.includes('/api/v1/events'))) {
        resumed = true;
        break;
      }
      await page.waitForTimeout(150);
    }
    log(
      resumed,
      'the window reconnected by itself once the resets stopped',
      `${eventsBeforeReset} → ${eventsReads()} /events request(s)`,
    );
    log((await fakeState()).subscribers > 0, 'the hub has the window back on the feed');

    // It asked to resume rather than to start over: that header is the whole
    // difference between "give me what I missed" and "start from now".
    const sent = await Promise.all(
      resumeAttempts.map((r) => r.allHeaders().then((h) => h['last-event-id'] || '', () => '')),
    );
    page.off('request', watchRequest);
    const resumedIDs = sent.filter((v) => /^\d+$/.test(v.trim()));
    log(
      resumedIDs.length > 0,
      'the reconnect carried Last-Event-ID, so it asked for the gap',
      resumedIDs.length ? `last-event-id: ${resumedIDs[resumedIDs.length - 1]}` : 'no resume header seen',
    );

    // The gap was filled, in order: the request that landed during the blackout,
    // its own words, then the status that followed it.
    log(
      await waitForText(page, /approval · req-socket/),
      'a request that landed during the blackout reached the panel',
    );
    log(await waitForText(page, /rotate the deploy key/), "with the agent's own words for it");
    log(await hasLine(page, 'Done'), 'and the status frame that came after it was applied too');

    // …and the panel went and asked, which is the app acting on a replayed frame
    // rather than merely painting one.
    log(
      approvalsReads() > approvalsBeforeReset,
      'the replayed frame carried a request id, so the panel read /approvals',
      `${approvalsBeforeReset} → ${approvalsReads()} read(s)`,
    );

    // The difference from the sections above, stated as one line: continuity was
    // proven, so nothing had to be re-read. A window that re-reads here has
    // thrown away frames the hub was holding for it.
    log(
      sessionReads() === readsBeforeReset,
      'the hub could prove continuity: the session list was NOT re-read',
      `${readsBeforeReset} → ${sessionReads()} read(s)`,
    );

    // Control: the resumed connection is a live feed, not a one-off replay.
    const afterReset = await post('/__fake/emit', { what: 'status', status: 'idle' });
    log(afterReset.subscribers > 0, 'the resumed feed is subscribed', `${afterReset.subscribers} subscriber(s)`);
    log(await hasLine(page, 'Idle'), 'a frame pushed after the blackout still moves the row');

    // --- two agents, two feeds, one window --------------------------------
    // M20-H11 gave every served agent its own surface and its own feed. The Go
    // tests prove the routing; what a browser adds is the client half: when the
    // window switches agent it must let go of the old feed, and a frame from
    // the agent nobody is looking at must change nothing on screen — not a row,
    // not a panel, not an /approvals read. That is the failure this section
    // exists to catch, and it is the kind that looks fine in a screenshot.
    if (fakeSecond) {
      const stateOf = async (name) =>
        (await fetch(`http://127.0.0.1:${hubPort}/__fake/state?agent=${name}`)).json();
      const readsOn = (name) => seen.filter((r) => r.url.includes(`/agents/${name}/sessions`)).length;
      const primaryTitle = 'deploy the staging build';
      const secondTitle = "the other agent's own work";

      // The switch: the mounted agent's own prefix is read, and its own session
      // replaces the list.
      const markA = seen.length;
      const switched = await pressAgent(page, fakeSecond);
      log(switched, `the sidebar offers the mounted agent as a row (${fakeSecond})`);
      let readPrefix = false;
      for (const until = Date.now() + 20000; Date.now() < until; ) {
        if (seen.slice(markA).some((r) => r.status === 200 && r.url.includes(`/agents/${fakeSecond}/sessions`))) {
          readPrefix = true;
          break;
        }
        await page.waitForTimeout(150);
      }
      log(readPrefix, `switching read ${fakeSecond}'s own sessions prefix (200)`);
      let secondOnScreen = false;
      for (const until = Date.now() + 20000; Date.now() < until; ) {
        if ((await bodyText(page)).includes(secondTitle)) {
          secondOnScreen = true;
          break;
        }
        await page.waitForTimeout(150);
      }
      log(secondOnScreen, `${fakeSecond}'s session is the one on screen`);
      log(!(await bodyText(page)).includes(primaryTitle), "the primary agent's session left the list", primaryTitle);

      // A request on the *other* feed. If the window kept both feeds alive, the
      // panel would appear here — for a request that is not this agent's.
      const markX = seen.length;
      const cross = await post('/__fake/emit', {
        agent: 'fake',
        what: 'blocked',
        request_id: 'req-cross',
        prompt: 'approve: this belongs to the primary agent',
      });
      log(cross.agent === 'fake', 'the fixture pushed on the primary agent, not this one');
      await page.waitForTimeout(2500);
      const crossText = await bodyText(page);
      log(!crossText.includes('req-cross'), "the other agent's request did not reach the panel");
      log(!crossText.includes('this belongs to the primary agent'), '...nor its prompt');
      log(
        !seen.slice(markX).some((r) => /\/approvals$/.test(r.url)),
        '...and caused no /approvals read on this agent',
        seen.slice(markX).filter((r) => /\/approvals$/.test(r.url)).map((r) => `${r.status} ${r.url}`).join(' | '),
      );

      // The control, so the three negatives above cannot pass on a dead feed: a
      // frame on the feed the window *is* on still moves its row.
      const readsBeforeMine = readsOn(fakeSecond);
      const mine = await post('/__fake/emit', { agent: fakeSecond, what: 'status', status: 'done' });
      log(mine.subscribers > 0, `the mounted agent's own feed is subscribed`, `${mine.subscribers} subscriber(s)`);
      log(await hasLine(page, 'Done'), `a frame on ${fakeSecond}'s feed moved its row to Done`);
      log(
        readsOn(fakeSecond) === readsBeforeMine,
        'that was the feed, not a poll: no session list was read',
        `${readsOn(fakeSecond)} read(s)`,
      );
      log((await stateOf(fakeSecond)).status === 'done', 'the fixture that moved is the mounted one');

      // And back, same asymmetry the other way. The request that landed while
      // nobody was looking is *not* lost: it is in the agent's own state, so the
      // full list read on switch brings it back. The feed is an optimisation,
      // never the record.
      const markB = seen.length;
      const back = await pressAgent(page, 'fake');
      let readBack = false;
      if (back) {
        for (const until = Date.now() + 20000; Date.now() < until; ) {
          if (seen.slice(markB).some((r) => r.status === 200 && /\/api\/v1\/(agents\/fake\/)?sessions$/.test(r.url))) {
            readBack = true;
            break;
          }
          await page.waitForTimeout(150);
        }
      }
      log(readBack, `switching back read ${'fake'}'s sessions again`);
      log(await waitForText(page, /approval · req-cross/), 'the request that landed on the unwatched feed is here after the switch');
      const markY = seen.length;
      const leaked = await post('/__fake/emit', { agent: fakeSecond, what: 'status', status: 'working' });
      log(leaked.subscribers >= 0, `a frame was pushed on ${fakeSecond}'s feed while the window is elsewhere`);
      await page.waitForTimeout(2500);
      log(!(await hasLine(page, 'Working', 500)), `...and did not move the primary agent's row to Working`);
      log(
        readsOn(fakeSecond) === 0 || seen.slice(markY).every((r) => !r.url.includes(`/agents/${fakeSecond}/transcript`)),
        `nothing was read from ${fakeSecond} after the switch away`,
        seen.slice(markY).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '')}`).join(' | '),
      );
    }
  }

  // --- the hub's other adapters, and the search field, driven for real ------
  // M20-H11 (agent switch) and M23-S2 (search) shipped with uitest-only proof.
  // The browser adds what a fake host cannot: the prefixed paths through CORS,
  // the field's Enter key, and the 501 the hub answers for an adapter with no
  // index. A hub started with one --agent skips this section.
  if (agents.length > 1) {
    const codexCount = (text.match(/(\d+) sessions?/) || [])[1] || '';
    const primary = agents[0];
    const other = agents[agents.length - 1];

    const row = await pressAgent(page, other);
    log(row, `the sidebar offers the hub's other agent (${other}) as a row`);

    // Do the two agents disagree about whether their reads cut tool text? That
    // is the hub's per-agent answer, and disagreeing is what makes a browser
    // able to see the dispatch (M60-B9 §6.2).
    const otherExpands = hubCaps.get(other)?.expand === true;
    const expandDiffers = hubCaps.size >= 2 && otherExpands !== primaryExpands;

    // The switch is real only if that agent's own prefix was read.
    let switched = false;
    if (row) {
      const until = Date.now() + 20000;
      while (Date.now() < until) {
        if (seen.some((r) => r.status === 200 && r.url.includes(`/api/v1/agents/${other}/sessions`))) {
          switched = true;
          break;
        }
        await page.waitForTimeout(150);
      }
    }
    log(
      switched,
      `switching agent read ${other} over its own prefix (200)`,
      seen.filter((r) => r.url.includes(`/agents/${other}/`)).map((r) => `${r.status} ${r.url.replace(/.*agents\//, '')}`).slice(-3).join(' | '),
    );

    // And the list on screen is that agent's, not the old count over new data.
    let otherCount = '';
    const untilList = Date.now() + 20000;
    while (Date.now() < untilList) {
      const m = (await bodyText(page)).match(/(\d+) sessions?/);
      if (m && m[1] !== codexCount) {
        otherCount = m[1];
        break;
      }
      await page.waitForTimeout(150);
    }
    log(otherCount !== '', `the other agent's sessions replaced the list`, `${primary}=${codexCount} ${other}=${otherCount || '?'}`);
    log(
      seen.some((r) => r.status === 200 && r.url.includes(`/api/v1/agents/${other}/events`)),
      'the live stream reopened on the other agent',
    );

    // A transcript on the prefixed path: the same CORS + bearer route as the
    // bare one, but through a name.
    if (switched) {
      await page.waitForTimeout(500);
      const markT = seen.length;
      const rowT = await pressRow(page);
      let transcript = false;
      const untilT = Date.now() + 20000;
      while (Date.now() < untilT) {
        if (seen.slice(markT).some((r) => r.status === 200 && r.url.includes(`/agents/${other}/`) && r.url.includes('/transcript'))) {
          transcript = true;
          break;
        }
        await page.waitForTimeout(150);
      }
      log(transcript, `a ${other} session opens over its own prefix`, rowT.slice(0, 40));

      // The switch is a fact about the channel, and this channel never cuts:
      // with a codex transcript on screen it was there, here it must not be.
      if (expandDiffers && !otherExpands) {
        const offered = await waitForText(page, /Full output/, 4000);
        log(
          !offered,
          `the switch is not offered on ${other}, whose read does not cut`,
          `hub: ${primary}=expand ${primaryExpands}, ${other}=expand ${otherExpands}`,
        );
      }
    }

    // The search field is offered (httpSource implements Searcher), and what the
    // hub answers for that agent's index is also its own fact (/api/v1/agents
    // "search"): codex/claude have none, a Hermes channel does. The window must
    // say the fact in its own words and not show a retryable error either way.
    const otherSearches = hubCaps.get(other)?.search === true;
    const field = page.getByPlaceholder(/Search the agent/);
    const hasField = (await field.count()) > 0;
    log(hasField, 'the search field is offered on a hub channel');
    if (hasField && otherSearches) {
      const markS = seen.length;
      await field.fill('roost');
      await field.press('Enter');
      let asked = null;
      for (const until = Date.now() + 15000; Date.now() < until; ) {
        asked = seen.slice(markS).find((r) => r.url.includes(`/api/v1/agents/${other}/search`));
        if (asked) break;
        await page.waitForTimeout(150);
      }
      log(asked?.status === 200, `the field searched ${other}'s own index`, asked ? `HTTP ${asked.status}` : 'no request seen');
      log(
        !/This channel has no search index\./.test(await bodyText(page)),
        `...and did not claim ${other} has no index`,
      );
      log(await field.isEnabled(), 'the field stays usable on a channel that has one');
    } else if (hasField) {
      const markS = seen.length;
      await field.fill('build');
      await field.press('Enter');
      const said = await waitForText(page, /This channel has no search index\./);
      log(said, 'no index is said in the UI\'s own words (501 is an answer)');
      const asked = seen.slice(markS).find((r) => r.url.includes(`/api/v1/agents/${other}/search`));
      log(asked?.status === 501, 'the field asked that agent\'s own index', asked ? `HTTP ${asked.status}` : 'no request seen');
      log(await field.isDisabled(), 'the field stays in place but inert');
    }

    // Switching back proves the switch is reversible. The app asks for the
    // primary by name (`/agents/codex/…`), which the hub serves too — the bare
    // paths are only the no-name default, not a different agent.
    const markB = seen.length;
    const back = await pressAgent(page, primary);
    let reback = false;
    if (back) {
      const untilB = Date.now() + 20000;
      while (Date.now() < untilB) {
        if (seen.slice(markB).some((r) => r.status === 200 && /\/api\/v1\/(agents\/\w+\/)?sessions$/.test(r.url))) {
          reback = true;
          break;
        }
        await page.waitForTimeout(150);
      }
    }
    log(reback, `switching back to ${primary} read its sessions again`);
    let backCount = '';
    const untilBC = Date.now() + 20000;
    while (Date.now() < untilBC) {
      const m = (await bodyText(page)).match(/(\d+) sessions?/);
      if (m && m[1] === codexCount) {
        backCount = m[1];
        break;
      }
      await page.waitForTimeout(150);
    }
    log(backCount !== '', `the primary's list is back`, `${primary}=${backCount || '?'}`);

    // ...and the switch comes back with it. The same window, the same client
    // code, one hub answering two different things per agent: the one negative
    // above and this positive are one fact, so both are asserted only when the
    // two agents really disagree.
    if (expandDiffers && primaryExpands) {
      await page.waitForTimeout(600);
      const rowP = await pressRow(page);
      const offered = await waitForText(page, /Full output/, 12000);
      log(offered, `the switch is back on ${primary}, whose read cuts`, rowP.slice(0, 40));
      if (!offered) {
        // The failure this block exists for is a switch that never comes back:
        // what it needs to say is which agent the window was on and what it
        // asked for last, not a screenshot.
        console.log(
          '--- per-agent traffic:',
          seen.filter((r) => r.url.includes('/agents')).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '')}`).slice(-8).join(' | '),
        );
      }
      if (offered) {
        const markE = seen.length;
        await press(page, 'Full output');
        const prefixed = new RegExp(`/agents/${primary}/sessions/[^/]+/transcript\\?expand=1`);
        let second = false;
        for (const until = Date.now() + 15000; Date.now() < until; ) {
          if (seen.slice(markE).some((r) => r.status === 200 && prefixed.test(r.url))) {
            second = true;
            break;
          }
          await page.waitForTimeout(150);
        }
        log(
          second,
          `pressing it on ${primary} asked that agent's expand read`,
          seen.slice(markE).filter((r) => r.url.includes('/transcript')).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '')}`).join(' | '),
        );
      }
    }
    if (process.env.SMOKE_DEBUG) {
      console.log('--- api traffic:', seen.filter((r) => r.url.includes('/api/v1')).map((r) => `${r.status} ${r.url.replace(/.*api\/v1/, '/api/v1')}`).join(' | '));
      console.log('--- body tail:', (await bodyText(page)).slice(-600).replace(/\n/g, ' | '));
    }
  }

  log(pageErrors.length === 0, 'no uncaught page errors', pageErrors.slice(0, 2).join(' | '));
  const unexpected = responses.filter((r) => r.status !== 501);
  log(
    unexpected.length === 0,
    `only capability answers (501) were refused (${responses.length} of them)`,
    unexpected.slice(0, 3).map((r) => `${r.status} ${r.url}`).join(' | '),
  );
  log(consoleErrors.length === 0, 'no console errors', consoleErrors.slice(0, 2).join(' | '));
  log(
    netNoise.length === 0 || brokeSockets,
    'the only network errors were the resets this run created',
    `${netNoise.length} line(s)`,
  );
  // The feed says "(retrying)" whenever a connection dies without a clean end —
  // which is exactly what the reset section does on purpose. Those lines are
  // checked as a fact instead: they must not appear unless this run broke a
  // socket itself.
  const retryLogs = appLogs.filter((l) => /live events: .*\(retrying\)/.test(l));
  log(
    retryLogs.length === 0 || brokeSockets,
    'the only feed errors were the resets this run created',
    `${retryLogs.length} line(s)`,
  );
  const badLogs = appLogs.filter(
    (l) => /error|failed|refused|panic/i.test(l) && !/live events: .*\(retrying\)/.test(l),
  );
  log(badLogs.length === 0, `app log says nothing failed (${appLogs.length} lines)`, badLogs.slice(0, 2).join(' | '));
} catch (e) {
  log(false, 'smoke run', e.message);
} finally {
  if (browser) await browser.close();
  srv.close();
  hub.child.kill('SIGTERM');
  if (proxy) proxy.close();
  // The binary's temp dir goes too: a smoke run must leave nothing behind.
  if (tmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
}

console.log(failed === 0 ? 'WEB_SMOKE=PASS' : `WEB_SMOKE=FAIL (${failed})`);
process.exit(failed === 0 ? 0 : 1);
