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
  //
  // armCut() is the same break at a chosen byte (M101-T4): it forwards the hub's
  // bytes up to and including the next `id: N` line and then resets, so the
  // client receives a frame's resume point and not its body. That is the exact
  // shape M100-T3 fixed in app/live.go, and it is the one thing a whole-socket
  // reset cannot produce: an RST between frames proves the client resumes, not
  // that it refuses to claim a frame it never got.
  //
  // Both directions are forwarded by hand rather than by pipe() because the cut
  // has to look at the hub→browser bytes; the parsing below keeps a small tail
  // so a frame split across two chunks is still recognised as one frame.
  function tcpProxy(target) {
    const sockets = new Set();
    // cut is the armed state: { waiters: [] }. A frame is cut on the hub's own
    // bytes, which is why the resume point it reports is the hub's fact.
    let cut = null;
    // resumes is every Last-Event-ID the browser sent on a feed request, in
    // order. The proxy is the witness because it sees the bytes: a Playwright
    // request listener can miss a reconnect that starts and ends between two of
    // its own turns, and the header is the whole criterion.
    const resumes = [];
    const openFeeds = new Set();
    let accepted = 0;
    const server = net.createServer((client) => {
      accepted++;
      const conn = accepted; // this socket's own id (not the running count)
      // openFeed is "this socket is serving a feed request right now", and
      // feedSeq is which feed request that was. Both matter: Chromium keeps an
      // abandoned socket open, the hub keeps pushing to the subscription that
      // outlived the page's interest in it, so a frame emitted for the live page
      // arrives on the zombie too. A cut that took the zombie would break a
      // stream nobody reads and leave the real one intact — the assertions would
      // then be about the wrong connection (M101-T4 §3).
      let openFeed = false;
      let feedSeq = 0;
      const upstream = net.connect(target, '127.0.0.1');
      for (const s of [client, upstream]) {
        sockets.add(s);
        s.on('error', () => {});
        s.on('close', () => sockets.delete(s));
      }
      // Everything below is per connection *and* per request: Chromium keeps
      // sockets alive and sends the feed on one it has already used, so "is this
      // the feed" has to be decided again on every request head. Deciding it
      // once per socket was the bug that made the first version of this cut
      // invisible (M101-T4 §3).
      let head = ''; // the request head being read, '' when none
      let headBroken = false; // a request too long to be HTTP we understand
      let isFeed = false; // the request this socket is serving now

      let tail = ''; // forwarded bytes not yet resolved into complete frames
      let lastCompleteID = '';
      // pending is the one partial line at the end of a feed response. Holding
      // only that is what makes an `id: N` line split across two TCP chunks one
      // line for the cut — and it never delays a complete line, so response
      // headers and heartbeats go out the moment they end.
      let pending = '';

      client.on('data', (b) => {
        if (!upstream.destroyed) upstream.write(b);
        if (headBroken) return;
        head += b.toString('latin1');
        const end = head.indexOf('\r\n\r\n');
        if (end < 0) {
          if (head.length > 16384) headBroken = true; // not a request head
          return;
        }
        const h = head.slice(0, end);
        head = '';
        const line0 = h.split('\r\n')[0];
        isFeed = /\/api\/v1\/events(\?|\s|$)/.test(line0);
        openFeed = isFeed;
        feedSeq = isFeed ? resumes.length : 0;
        if (isFeed) openFeeds.add(conn);
        else openFeeds.delete(conn);
        // A new request on this socket starts a new response: the previous
        // one's partial line and frame counter are over.
        tail = '';
        pending = '';
        lastCompleteID = '';
        if (!isFeed) return;
        const m = /\r\nlast-event-id:[ \t]*(\S*)/i.exec(h);
        resumes.push(m ? m[1] : '');
      });
      client.on('end', () => upstream.end());
      client.on('close', () => {
        openFeeds.delete(conn);
      });

      upstream.on('data', (b) => {
        if (!isFeed) {
          if (!client.destroyed) client.write(b);
          return;
        }
        // Outside an armed cut the bytes go straight through, exactly as the
        // pipe did: this proxy is in the path of every browser run, and a
        // proxy that re-frames the feed is a second thing that can be wrong.
        if (!cut) {
          if (!client.destroyed) client.write(b);
          const text = b.toString('latin1');
          tail += text;
          let j;
          while ((j = tail.indexOf('\n\n')) >= 0) {
            const block = tail.slice(0, j);
            tail = tail.slice(j + 2);
            const id = /(?:^|\n)id: (\d+)/.exec(block);
            if (id) lastCompleteID = id[1];
          }
          if (tail.length > 64 * 1024) tail = tail.slice(-4096);
          return;
        }
        // Armed: pending is everything since the last frame boundary, so the
        // frame that carries the needle is seen whole before any of it goes
        // out. That is what makes the cut exact — see below.
        pending += b.toString('latin1');
        let end;
        while ((end = pending.indexOf('\n\n')) >= 0) {
          const frame = pending.slice(0, end + 2);
          pending = pending.slice(end + 2);
          // The armed cut is tied to the frame that carries `needle` (the
          // request id this run just emitted), not to "the next id line on
          // whichever socket": Chromium keeps sockets alive and reuses them, so
          // a socket-order guess cuts a stream the page has already left
          // (M101-T4 §3). Only the subscribed connection ever receives the
          // frame, so only it can be cut.
          // Only a feed the caller owns is cut: `after` is the feed count when
          // the cut was armed, so a socket the page left behind (Chromium keeps
          // them, the hub keeps pushing) cannot be the one that breaks. See
          // openFeed above and M101-T4 §3.
          if (cut && openFeed && feedSeq > cut.after && frame.includes(cut.needle)) {
            const m = /(^|\n)id: (\d+)\n/.exec(frame);
            const cutID = m ? m[2] : '';
            const before = m ? frame.slice(0, m.index + m[0].length) : '';
            // Forward the id line and nothing after it: the client learns the
            // frame's resume point and never its body.
            forward(Buffer.from(before, 'latin1'));
            const armed = cut;
            cut = null;
            for (const w of armed.waiters) w({ cutID, lastCompleteID, conn });
            // RST, exactly as reset() does: the client gets a failed read.
            try {
              client.resetAndDestroy();
            } catch {
              client.destroy();
            }
            try {
              upstream.resetAndDestroy();
            } catch {
              upstream.destroy();
            }
            return;
          }
          forward(Buffer.from(frame, 'latin1'));
        }
      });
      upstream.on('end', () => client.end());

      // forward writes and keeps lastCompleteID honest: a frame is complete on
      // the blank line that ends it (the same rule the app's parser uses).
      function forward(buf) {
        if (!buf || buf.length === 0) return;
        if (!client.destroyed) client.write(buf);
        tail += buf.toString('latin1');
        let i;
        while ((i = tail.indexOf('\n\n')) >= 0) {
          const block = tail.slice(0, i);
          tail = tail.slice(i + 2);
          const id = /(?:^|\n)id: (\d+)/.exec(block);
          if (id) lastCompleteID = id[1];
        }
        if (tail.length > 64 * 1024) tail = tail.slice(-4096);
      }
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
          // armCut arms the next frame that carries `needle` to be cut in half,
          // on a feed connection opened after `after` (default: all of them).
          // It resolves once the cut has happened, with the id the client was
          // told about and the id of the last frame that really completed on
          // that connection.
          armCut(needle, { after = 0, timeoutMs = 20000 } = {}) {
            return new Promise((done) => {
              const armed = { waiters: [], needle, after };
              cut = armed;
              const timer = setTimeout(() => {
                if (cut === armed) cut = null;
                done({ cutID: '', lastCompleteID: '', conn: 0, timedOut: true });
              }, timeoutMs);
              armed.waiters.push((r) => {
                clearTimeout(timer);
                done({ ...r, timedOut: false });
              });
            });
          },
          // feedResumes is every Last-Event-ID the browser sent on a feed
          // request so far, in order ('' when it asked for a fresh stream).
          feedResumes() {
            return [...resumes];
          },
          // stats is how a failing assertion says which half failed: how many
          // sockets were accepted at all, and what the feed connections asked.
          stats() {
            return { accepted, resumes: [...resumes], openFeeds: [...openFeeds] };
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

  // waitHealthz waits for *this run's* hub, not for "something is listening".
  //
  // `/healthz` is unauthenticated on purpose (it is the one route a load balancer
  // may ask), so a hub left behind by an earlier probe answers it too — and it
  // answered with a different token. That is exactly what happened here (M234-B1):
  // a stale `fakehub` from a previous run held the port, this function said "the
  // hub is up", and every criterion below went red with `401 Token rejected`
  // against a hub the test never started. The token is the run's own, so it is
  // what distinguishes our hub from a leftover one: a 200 on an authenticated
  // read, or the failure is "the port is not ours".
  async function waitHealthz(timeoutMs = 20000) {
    const deadline = Date.now() + timeoutMs;
    let last = '';
    while (Date.now() < deadline) {
      try {
        const r = await fetch(`http://127.0.0.1:${cfg.hubPort}/healthz`);
        if (r.ok) {
          const mine = await fetch(`http://127.0.0.1:${cfg.hubPort}/api/v1/agents`, {
            headers: { Authorization: `Bearer ${cfg.token}` },
          });
          if (mine.ok) return true;
          // Someone else's hub is holding this port. Saying so beats 20 seconds
          // of silence followed by a wall of 401s.
          last = `the hub on port ${cfg.hubPort} did not accept this run's token (HTTP ${mine.status}) — a leftover process is holding the port`;
          break;
        }
        last = `HTTP ${r.status}`;
      } catch (e) {
        last = e.message;
      }
      await new Promise((r) => setTimeout(r, 200));
    }
    if (last) console.log(`     waitHealthz: ${last}`);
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
  //
  // The chevron lives in a GlyphLabel, whose word is a `.asuka-button-title` on a
  // real `<button>` — not a `.asuka-text` on a `div[role=button]` (M234-B1). The
  // old selector matched neither, so this returned false on a screen that had
  // the row, and three criteria read as "the row never existed".
  async function pressFold(page) {  return page.evaluate(() => {
      const els = [...document.querySelectorAll('.asuka-text, .asuka-button-title')].filter(
        (e) => e.textContent.trim().startsWith('▸') && e.getBoundingClientRect().width > 0,
      );
      const el = els[els.length - 1];
      if (!el) return false;
      const target = el.closest('div[role=button], button') || el;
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
      [...document.querySelectorAll('.asuka-text, .asuka-button-title')]
        .filter((e) => /^[▸▾] /.test(e.textContent.trim()) && e.getBoundingClientRect().width > 0)
        .map((e) => e.textContent.trim()),
    );
  }

  // pressRow presses the first sidebar row whose title line is not chrome.
  //
  // Rows are `<button role=button>` on this build (the framework draws a pressable
  // as a real button), so both shapes are searched: a selector that only knew
  // `div[role=button]` found nothing and every row criterion went red on a list
  // that was on screen (M234-B1).
  async function pressRow(page) {
    return page.evaluate((chromeLabels) => {
      const chrome = new Set(chromeLabels);
      for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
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
        const target = el.closest('div[role=button], button[role=button]');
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

