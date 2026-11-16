// Shared helpers for the browser smoke shards (scripts/smoke/*.mjs). Everything
// here is bound to one run's configuration: the runner builds it once and hands
// the result to every shard through ctx, so the shards never re-derive a port,
// a token or a URL (and a shard cannot silently talk to the previous run's hub).
import http from 'node:http';
import net from 'node:net';
import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';

// M96-S13: the suffix the window appends to the channel tag when the hub says
// the agent behind it has no event subscription (app/channel.go's noPushSuffix).
// Shards assert it rather than re-deriving the wording.
export const noPushTag = ' (no push)';

export const MIME = {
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

// makeLog is the run's one scorekeeper: "ok" / "FAIL" lines and the failure
// count the runner exits on. Shards only ever call log().
export function makeLog() {
  let failed = 0;
  const log = (ok, what, detail = '') => {
    console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${detail ? ` — ${detail}` : ''}`);
    if (!ok) failed++;
  };
  return { log, failed: () => failed };
}

// makeLib binds the helpers to cfg:
//   { cfg.repo, webDir, cfg.webPort, cfg.hubPort, cfg.token, cfg.origin, cfg.agents, cfg.servedAgents,
//     cfg.fakeHub, cfg.fakeSecond, cfg.hermesURL }
export function makeLib(cfg) {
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
    return new Promise((r) => srv.listen(cfg.webPort, '127.0.0.1', () => r(srv)));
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
    const bin = path.join(tmpDir, cfg.fakeHub ? 'fakehub' : 'roostd');
    const pkg = cfg.fakeHub ? './scripts/fakehub' : './cmd/roostd';
    const build = spawn('go', ['build', '-o', bin, pkg], { cwd: cfg.repo, stdio: 'inherit' });
    return new Promise((resolve, reject) => {
      build.on('exit', (code) => {
        if (code !== 0) return reject(new Error(`go build ${pkg} exited ${code}`));
        const args = cfg.fakeHub
          ? [
              '--listen', `127.0.0.1:${cfg.hubPort}`, '--token', cfg.token, '--allow-origin', cfg.origin,
              ...(cfg.fakeSecond ? ['--second-agent', cfg.fakeSecond] : []),
              ...(cfg.fakeDead ? ['--dead-agent', cfg.fakeDead] : []),
            ]
          : [
              'serve',
              ...cfg.agents.flatMap((a) => ['--agent', a]),
              '--listen', `127.0.0.1:${cfg.hubPort}`,
              '--token', cfg.token,
              '--allow-origin', cfg.origin,
              ...(cfg.hermesURL ? ['--hermes-url', cfg.hermesURL] : []),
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
        const r = await fetch(`http://127.0.0.1:${cfg.hubPort}/healthz`);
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
          port: cfg.hubPort,
          path,
          method: 'GET',
          headers: { Authorization: `Bearer ${cfg.token}` },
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
      // are pressable too: a row picker that grabbed one would switch cfg.agents
      // instead of opening a session.
      ...(cfg.servedAgents.length > 1 ? cfg.servedAgents : []),
      // A dead agent's row carries its reason in the label (M86-B18), so the
      // name alone would not match and the picker would switch agents instead.
      ...(cfg.fakeDead ? [`${cfg.fakeDead} (unavailable)`] : []),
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
  return {
    serve, tcpProxy, startHub, waitHealthz, bodyText, hubJSON, press, pressLabel,
    pressFold, foldLabels, pressRow, pressAgent, waitGone, waitForText, hasLine,
    noPushTag,
    tmpDir: () => tmpDir,
  };
}

