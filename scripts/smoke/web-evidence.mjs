// web-evidence.mjs is F5's *visual* half: the built Web bundle, in a real
// headless Chromium, against a hub that is already running — and a screenshot
// of each screen it proves.
//
// scripts/web-smoke.mjs already asks the browser questions (and answers them
// from the DOM and the wire). This probe exists for the one thing it cannot
// give: an image a person can look at. It starts nothing but a static server
// and a browser: the hub is the caller's, so the run can only target a hub
// someone prepared, and no fake backend is mounted here by construction
// (`--fake-hub` lives in web-smoke.mjs; this file has no such flag).
//
//   NODE_PATH=/usr/lib/node_modules node scripts/smoke/web-evidence.mjs \
//     --web-dir dist/web --hub http://127.0.0.1:7801 --token TOK --output /tmp/f5web
//
// The bundle is served from `--port` (default 7812) rather than an ephemeral
// port, because the hub's CORS allow-list has to name this origin before the
// browser may read it: the caller starts the hub with
// `--allow-origin http://127.0.0.1:<port>` and both sides agree without a
// handshake this probe would have to invent.
//
// It writes nothing durable: the browser profile is throwaway and the hub gets
// its token on argv (this probe never reads ~/.config/roost).
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';

const argv = process.argv.slice(2);
const arg = (name, fallback) => {
  const i = argv.indexOf(`--${name}`);
  return i >= 0 && argv[i + 1] ? argv[i + 1] : fallback;
};
const webDir = path.resolve(arg('web-dir', 'dist/web'));
const hubURL = arg('hub', 'http://127.0.0.1:7801');
const token = arg('token', '');
const output = path.resolve(arg('output', '/tmp/roost-web-evidence'));
const port = Number(arg('port', 7812));

let chromium;
try {
  const m = await import('playwright');
  chromium = m.chromium ?? m.default?.chromium;
} catch {
  const m = await import('/usr/lib/node_modules/playwright/index.js');
  chromium = m.chromium ?? m.default?.chromium;
}

let failed = 0;
const log = (ok, what, detail = '') => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${detail ? ` — ${detail}` : ''}`);
  if (!ok) failed++;
};

// A static server for the bundle. The build's own files, served as-is: a
// wrong MIME type here would be this probe's bug, not the bundle's.
const mime = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.wasm': 'application/wasm',
  '.json': 'application/json',
  '.webmanifest': 'application/manifest+json',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.css': 'text/css; charset=utf-8',
  '.ico': 'image/x-icon',
};
const srv = http.createServer((req, res) => {
  const rel = decodeURIComponent(new URL(req.url, 'http://x').pathname);
  let file = path.join(webDir, rel === '/' ? 'index.html' : rel);
  if (!file.startsWith(webDir) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) {
    file = path.join(webDir, 'index.html');
  }
  res.writeHead(200, { 'Content-Type': mime[path.extname(file)] || 'application/octet-stream' });
  res.end(fs.readFileSync(file));
});
await new Promise((r, j) => srv.listen(port, '127.0.0.1', r).on('error', j));
const origin = `http://127.0.0.1:${port}`;

fs.rmSync(output, { recursive: true, force: true });
fs.mkdirSync(output, { recursive: true });

let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const pageErrors = [];
  page.on('pageerror', (e) => pageErrors.push(String(e)));

  const press = async (label) => {
    // asuka's pressables listen for pointerdown/up with isPrimary, which a bare
    // click() does not produce (scripts/smoke/lib.mjs does the same).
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
    }, label);
    if (hit) await page.waitForTimeout(300);
    return hit;
  };
  const body = () => page.evaluate(() => document.body.innerText);
  const waitFor = async (re, ms = 20000) => {
    const until = Date.now() + ms;
    while (Date.now() < until) {
      if (re.test(await body())) return true;
      await page.waitForTimeout(150);
    }
    return false;
  };

  await page.goto(origin, { waitUntil: 'load' });
  log(await waitFor(/Set a hub to continue|sessions?/), 'the bundle boots in a real Chromium');
  await page.screenshot({ path: path.join(output, '01-first-run.png') });

  // The settings panel, filled as a person would fill it.
  log(await press('Settings'), 'Settings opens the panel');
  const fields = page.locator('input.asuka-field');
  await fields.nth(0).fill(hubURL);
  await fields.nth(1).fill(token);
  await page.waitForTimeout(200);
  await page.screenshot({ path: path.join(output, '02-settings.png') });
  await press('Save');
  await page.waitForTimeout(400);
  if (await press('Done')) await page.waitForTimeout(200);

  const listed = await waitFor(/[1-9]\d* sessions?/);
  log(listed, 'the browser lists the hub\'s sessions', (await body()).match(/\d+ sessions?/)?.[0] ?? 'none');
  await page.screenshot({ path: path.join(output, '03-sessions.png') });

  // One session, opened: the transcript is the same hub's read.
  const clicked = await page.evaluate(() => {
    const chrome = new Set(['Refresh', 'New session', 'Settings', '↑', 'Done', 'Send', 'Cancel', 'Save', 'Test connection', 'Sessions']);
    for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
      const t = el.textContent.trim().split('\n')[0].trim();
      if (!t || chrome.has(t)) continue;
      if (el.getBoundingClientRect().width <= 0) continue;
      const r = el.getBoundingClientRect();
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
  });
  log(clicked !== '', 'a session row was clickable', clicked.slice(0, 60));
  const read = await waitFor(/tokens:|Assistant|user/, 20000);
  log(read, 'the transcript rendered in the browser');
  await page.waitForTimeout(600);
  await page.screenshot({ path: path.join(output, '04-transcript.png') });
  log(pageErrors.length === 0, 'no uncaught page errors', pageErrors.slice(0, 2).join(' | '));
} finally {
  if (browser) await browser.close();
  srv.close();
}

console.log(failed === 0 ? 'WEB_EVIDENCE=PASS' : `WEB_EVIDENCE=FAIL (${failed})`);
console.log(`screenshots: ${output}`);
process.exit(failed === 0 ? 0 : 1);
