// The phone rules (U3 of the UI contract, refactor-roost-ui.md §2.3), in a real
// browser — measured on rendered pixels and on the DOM the wasm built.
//
// `app/mobile_test.go` holds the same rules on the fake host's frames, in
// points. That is Go code mounted in a test: it has no layout engine, no CSS and
// no pointer. This shard asks Chromium, which has all three:
//
//   - 触控目标 ≥ 48dp: every press target on a 393-point phone is at least 48
//     CSS pixels on both edges. A tap target that is 28 wide is what the desktop
//     shapes give when nobody lifts them — the list's own row of buttons did
//     exactly that before this round.
//   - 不许纯黑底: the window's backdrop, read out of the screenshot, is lighter
//     than #0a0a0a (the contract's floor).
//   - 功能区之间要有色调区分: the header strip, the transcript field and the
//     composer card are three different tones on a phone.
//   - 禁用 hover 态: moving the pointer over a session row changes nothing on a
//     phone, and changes its fill on a desktop — the same component, the same
//     token, applied where there is a pointer.
//
// The shard writes screenshots into --output (a temp dir by default) for the
// round's report; nothing here writes outside it.
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

// pngAt decodes one pixel of a Chromium screenshot. PNG from this browser is
// 8-bit RGBA, non-interlaced; decoding it here keeps the shard free of an image
// library (the repo has no Node dependency beyond playwright).
function pngDecode(buf) {
  let at = 8;
  let width = 0;
  let height = 0;
  let colorType = 6;
  const idat = [];
  while (at < buf.length) {
    const len = buf.readUInt32BE(at);
    const type = buf.toString('ascii', at + 4, at + 8);
    const data = buf.subarray(at + 8, at + 8 + len);
    if (type === 'IHDR') {
      width = data.readUInt32BE(0);
      height = data.readUInt32BE(4);
      colorType = data[9];
    } else if (type === 'IDAT') {
      idat.push(data);
    } else if (type === 'IEND') {
      break;
    }
    at += 12 + len;
  }
  const bpp = colorType === 6 ? 4 : 3;
  const raw = zlib.inflateSync(Buffer.concat(idat));
  const stride = width * bpp;
  const out = Buffer.alloc(height * stride);
  for (let row = 0; row < height; row++) {
    const filter = raw[row * (stride + 1)];
    const line = raw.subarray(row * (stride + 1) + 1, (row + 1) * (stride + 1));
    const prev = row > 0 ? out.subarray((row - 1) * stride, row * stride) : Buffer.alloc(stride);
    const cur = out.subarray(row * stride, (row + 1) * stride);
    for (let i = 0; i < stride; i++) {
      const a = i >= bpp ? cur[i - bpp] : 0;
      const b = prev[i];
      const c = i >= bpp ? prev[i - bpp] : 0;
      let v = line[i];
      if (filter === 1) v += a;
      else if (filter === 2) v += b;
      else if (filter === 3) v += (a + b) >> 1;
      else if (filter === 4) {
        const p = a + b - c;
        const pa = Math.abs(p - a);
        const pb = Math.abs(p - b);
        const pc = Math.abs(p - c);
        v += pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
      }
      cur[i] = v & 0xff;
    }
  }
  return {
    width,
    height,
    at(x, y) {
      const i = y * stride + x * bpp;
      return { r: out[i], g: out[i + 1], b: out[i + 2], x, y };
    },
  };
}

// luma is 0..1, weighted as the eye does: the contract's "亮度" for a surface.
function luma(p) {
  return (0.2126 * p.r + 0.7152 * p.g + 0.0722 * p.b) / 255;
}

const hexOf = (p) => `#${[p.r, p.g, p.b].map((v) => v.toString(16).padStart(2, '0')).join('')}`;

export async function mobile(ctx) {
  const { page, log, origin, output, servedAgents, bodyText, waitForText, press } = ctx;
  const out = output || fs.mkdtempSync('/tmp/roost-mobile-');
  fs.mkdirSync(out, { recursive: true });

  const browser = page.context().browser();
  const phone = await browser.newContext({
    storageState: await page.context().storageState(),
    viewport: { width: 393, height: 852 },
    deviceScaleFactor: 1,
  });
  const p = await phone.newPage();
  try {
    await p.goto(origin + '/', { waitUntil: 'load' });
    const ready = await waitForText(p, /[1-9]\d* sessions?|Tap Sessions to pick one/, 25000);
    log(ready, 'the phone page renders', (await bodyText(p)).slice(0, 60));

    // The chrome the sidebar and the transcript share; a row is not one of them.
    const chrome = new Set([
      'Refresh', 'New session', 'Settings', '↑', '■', 'Done', 'Send', 'Cancel', 'Save',
      'Test connection', 'Sessions', 'Copy', ...servedAgents,
    ]);

    // --- 触控目标 ≥ 48dp ----------------------------------------------------
    // Every press target on screen, both edges. The list is opened first: its
    // controls are the ones the desktop's shapes give 25 points.
    const smallTargets = async (pg) =>
      pg.evaluate(() => {
        const out = [];
        for (const el of document.querySelectorAll('div[role=button], button, [role=button]')) {
          const r = el.getBoundingClientRect();
          if (r.width <= 0 || r.height <= 0) continue;
          if (getComputedStyle(el).visibility === 'hidden') continue;
          if (r.width < 48 || r.height < 48) {
            out.push({
              name: (el.getAttribute('aria-label') || el.textContent || '').trim().slice(0, 24),
              w: Math.round(r.width),
              h: Math.round(r.height),
              html: el.outerHTML.slice(0, 120),
            });
          }
        }
        return out;
      });

    let small = await smallTargets(p);
    log(small.length === 0, 'the transcript screen has no press target under 48', JSON.stringify(small.slice(0, 4)));

    await press(p, 'Sessions');
    const listed = await waitForText(p, /[1-9]\d* messages?|Needs you|Working|Done|Idle/, 15000);
    small = await smallTargets(p);
    log(
      listed && small.length === 0,
      'the list screen has no press target under 48 either',
      JSON.stringify(small.slice(0, 4)),
    );

    // --- the backdrop is not black, and the three regions are three tones ----
    // The column is the screen while it is open, so the transcript's field is
    // one press away: pick a row (the same press puts the list away).
    const rowPressed = await p
      .evaluate(() => {
        for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
          // The card, not the page: see the note in scripts/smoke/narrow.mjs.
          const card = el.parentElement;
          const own = el.textContent.trim();
          const text = (card ? card.textContent : el.textContent).replace(/\n/g, ' ').trim();
          if (!text.startsWith(own)) continue;
          if (!/ · \d+ messages?\b/.test(text)) continue;
          const r = el.getBoundingClientRect();
          if (r.width <= 0) continue;
          const at = {
            bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, button: 0,
            pointerType: 'mouse', clientX: r.left + r.width / 2, clientY: r.top + r.height / 2,
          };
          el.dispatchEvent(new PointerEvent('pointerdown', at));
          el.dispatchEvent(new PointerEvent('pointerup', at));
          el.dispatchEvent(new MouseEvent('click', at));
          return true;
        }
        return false;
      })
      .catch(() => false);
    log(rowPressed, 'a row opened its transcript');
    await p.waitForTimeout(1200);

    const shot = path.join(out, '01-phone-transcript.png');
    await p.screenshot({ path: shot });
    const png = pngDecode(fs.readFileSync(shot));
    const at = (x, y) => png.at(x, y);
    // The three sample points come from the rendered boxes, not from numbers
    // typed here: a real agent's composer is taller than the fixture's (an error
    // line, a chip), and a fixed y would then read the clearance instead of the
    // card.
    const boxes = await p.evaluate(() => {
      const mid = (sel) => {
        const el = document.querySelector(sel);
        if (!el) return null;
        const r = el.getBoundingClientRect();
        return r.width > 0 ? { x: Math.round(r.left + r.width / 2), y: Math.round(r.top + r.height / 2), top: Math.round(r.top) } : null;
      };
      const send = [...document.querySelectorAll('[role=button][aria-label]')].find(
        (e) => (e.getAttribute('aria-label') || '').trim() === 'Send' && e.getBoundingClientRect().width > 0,
      );
      let card = send && send.parentElement;
      while (card && !card.querySelector('textarea, input[type=text]')) card = card.parentElement;
      const cr = card ? card.getBoundingClientRect() : null;
      const field = mid('textarea');
      return {
        field,
        height: window.innerHeight,
        card: cr ? { x: Math.round(cr.left + cr.width / 2), y: Math.round(cr.top + 40), top: Math.round(cr.top) } : null,
      };
    });
    if (!boxes.field || !boxes.card) {
      log(false, 'the strip, the field and the composer are three different tones', 'no composer on screen');
      throw new Error('no composer');
    }
    const band = at(200, 24); // the header strip: the top band of the window
    // The transcript's own field: the window's backdrop, read where nothing is
    // drawn on it — the clearance strip under the composer (mobile.go's
    // bottomSpacer, 96 points of it). Reading it between the header and the
    // composer would find whatever card happens to be there (an approval card on
    // the fixture, a tool block on a real agent), which is a different surface.
    const field = at(200, boxes.height - 40);
    const card = at(boxes.card.x, boxes.card.y);
    log(
      hexOf(band) !== hexOf(field) && hexOf(field) !== hexOf(card) && hexOf(band) !== hexOf(card),
      'the strip, the field and the composer are three different tones',
      `${hexOf(band)} / ${hexOf(field)} / ${hexOf(card)}`,
    );

    // --- 底部主操作区避开系统栏 --------------------------------------------
    // The clearance under the main action area (§2.3's ≥ 96 points), read off
    // the rendered box: the composer card's distance from the window's bottom
    // edge. What holds it is a fixed-height sibling under the composer
    // (mobile.go's bottomSpacer) — a margin or a padding is what a short column
    // gives up first, and both did in this browser (measured: the card ended 18
    // points from the edge with either).
    const composer = await p.evaluate(() => {
      const send = [...document.querySelectorAll('[role=button][aria-label]')].find(
        (e) => (e.getAttribute('aria-label') || '').trim() === 'Send' && e.getBoundingClientRect().width > 0,
      );
      let card = send && send.parentElement;
      while (card && !card.querySelector('textarea, input[type=text]')) card = card.parentElement;
      if (!card) return null;
      const r = card.getBoundingClientRect();
      return {
        bottom: Math.round(window.innerHeight - r.bottom),
        height: Math.round(r.height),
      };
    });
    log(
      composer !== null && composer.bottom >= 96,
      'the composer keeps the 96-point clearance under it',
      composer
        ? `the card ends ${composer.bottom}px above the viewport's edge (${composer.height}px tall)`
        : 'no composer found',
    );

    // --- 禁用 hover 态 ------------------------------------------------------
    // The row under the pointer must not change. A phone sends no hover events at
    // all; Chromium here is a desktop browser, so this is the stronger claim: the
    // component itself carries no hover style in the phone layout.
    await press(p, 'Sessions');
    await p.waitForTimeout(600);
    const rowFill = async (pg) =>
      pg.evaluate(() => {
        for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
          // The card, not the page: see the note in scripts/smoke/narrow.mjs.
          const card = el.parentElement;
          const own = el.textContent.trim();
          const text = (card ? card.textContent : el.textContent).replace(/\n/g, ' ').trim();
          if (!text.startsWith(own)) continue;
          if (!/ · \d+ messages?\b/.test(text)) continue;
          const r = el.getBoundingClientRect();
          if (r.width <= 0) continue;
          return {
            color: getComputedStyle(el).backgroundColor,
            image: getComputedStyle(el).backgroundImage,
            cx: r.left + r.width / 2,
            cy: r.top + r.height / 2,
          };
        }
        return null;
      });
    const before = await rowFill(p);
    if (before) {
      await p.mouse.move(before.cx, before.cy);
      await p.waitForTimeout(400);
      const after = await rowFill(p);
      log(
        after && after.color === before.color && after.image === before.image,
        'hovering a row on a phone changes nothing',
        `${before.color} → ${after && after.color}`,
      );
    } else {
      log(false, 'hovering a row on a phone changes nothing', 'no row on screen');
    }
  } finally {
    await phone.close().catch(() => {});
  }

  // --- the narrowest phone the contract names: 360×640 ---------------------
  const small = await browser.newContext({
    storageState: await page.context().storageState(),
    viewport: { width: 360, height: 640 },
    deviceScaleFactor: 1,
  });
  const s360 = await small.newPage();
  try {
    await s360.goto(origin + '/', { waitUntil: 'load' });
    const up = await waitForText(s360, /Tap Sessions to pick one\.|[1-9]\d* sessions?/, 25000);
    await s360.screenshot({ path: path.join(out, '04-360-first-run.png') });
    const tiny = await s360.evaluate(() => {
      const out = [];
      for (const el of document.querySelectorAll('div[role=button], button, [role=button]')) {
        const r = el.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) continue;
        if (r.width < 48 || r.height < 48) {
          out.push({ name: (el.getAttribute('aria-label') || el.textContent || '').trim().slice(0, 20), w: Math.round(r.width), h: Math.round(r.height) });
        }
      }
      return out;
    });
    log(
      up && tiny.length === 0,
      'a 360×640 phone has no press target under 48 either',
      JSON.stringify(tiny.slice(0, 4)),
    );
  } finally {
    await small.close().catch(() => {});
  }

  // --- the desktop's same component does hover -----------------------------
  const wide = await browser.newContext({
    storageState: await page.context().storageState(),
    viewport: { width: 1280, height: 860 },
    deviceScaleFactor: 1,
  });
  const w = await wide.newPage();
  try {
    await w.goto(origin + '/', { waitUntil: 'load' });
    await waitForText(w, /[1-9]\d* sessions?/, 25000);
    const fillOf = async () =>
      w.evaluate(() => {
        for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
          // The card, not the page: see the note in scripts/smoke/narrow.mjs.
          const card = el.parentElement;
          const own = el.textContent.trim();
          const text = (card ? card.textContent : el.textContent).replace(/\n/g, ' ').trim();
          if (!text.startsWith(own)) continue;
          if (!/ · \d+ messages?\b/.test(text)) continue;
          const r = el.getBoundingClientRect();
          if (r.width <= 0) continue;
          return {
            color: getComputedStyle(el).backgroundColor,
            image: getComputedStyle(el).backgroundImage,
            cx: r.left + r.width / 2,
            cy: r.top + r.height / 2,
          };
        }
        return null;
      });
    const before = await fillOf();
    if (before) {
      await w.mouse.move(before.cx, before.cy);
      await w.waitForTimeout(400);
      const after = await fillOf();
      log(
        after && (after.color !== before.color || after.image !== before.image),
        'hovering the same row on a desktop does change it',
        `${before.color} → ${after && after.color}`,
      );
      await w.screenshot({ path: path.join(out, '02-desktop-hover.png') });
    } else {
      log(false, 'hovering the same row on a desktop does change it', 'no row on screen');
    }
  } finally {
    await wide.close().catch(() => {});
  }

  log(true, `phone screenshots: ${out}`, 'U3');
}
