// The narrow-window rules (M78-B15) in a real browser.
//
// Below 700 points the session column is the reader's to open and starts away;
// the empty state has to name the header's button instead of "the left"; and the
// press that opens a transcript is also the press that is done with the list.
// `app/narrow_test.go` proves the layout at 393×852 on the fake host — that is Go
// code mounted in a test, not the shipped wasm bundle. The run's own page is
// 1280 wide, which is above the breakpoint, so nothing in this suite had ever
// seen the narrow branch in Chromium (M78-B15 §5 blind spot 1).
//
// This page is a fresh one: a second context seeded with the first context's
// storage (so it inherits the hub URL and token the browser pass saved) at
// 393×852 — the viewport the emulator measured (M77-D9). A fresh load matters:
// the first screen of a phone is the claim, and the run's own page already has a
// session selected.
export async function narrow(ctx) {
  const {
    page, log, origin, servedAgents, bodyText, waitForText, waitGone, press, pressRow, hasLine,
  } = ctx;

  // A session row is the pressable whose second line is the meta line ("cli ·
  // just now · 2 msgs"). Counting every pressable would not work: roost draws
  // its own rows (not the framework's sidebar widget), and the page carries other
  // pressables — approval choices, the composer — that have nothing to do with
  // the column. The meta line is what makes a row a row.
  const chrome = [
    'Refresh', 'New session', 'Settings', '↑', 'Done', 'Send', 'Cancel', 'Save',
    'Test connection', 'Sessions', ...servedAgents,
  ];
  const rowTitles = (pg) =>
    pg.evaluate((skip) => {
      const set = new Set(skip);
      const out = [];
      for (const el of document.querySelectorAll('div[role=button]')) {
        const text = el.textContent.trim();
        const first = text.split('\n')[0].trim();
        if (!first || set.has(first) || /^[▸▾] /.test(first)) continue;
        if (!/ \d+ msgs?$/.test(text.replace(/\n/g, ' '))) continue;
        const r = el.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) continue;
        out.push(first);
      }
      return out;
    }, chrome);
  const shownText = (pg, wanted) =>
    pg.evaluate(
      (w) =>
        [...document.querySelectorAll('.asuka-text, .asuka-button-title, .asuka-bar-title')].filter(
          (e) => e.textContent.trim() === w && e.getBoundingClientRect().width > 0,
        ).length,
      wanted,
    );

  // --- the window the rest of the run uses: wide, column, no toggle --------
  const wideRows = await rowTitles(page);
  log(
    wideRows.length > 0 && (await shownText(page, 'Sessions')) === 0,
    'a wide window keeps its column and has no toggle',
    `${wideRows.length} row(s)`,
  );

  // The saved hub travels with storageState, so this page is a phone that has
  // already been told where the hub is — no settings panel in the middle.
  const phoneCtx = await page
    .context()
    .browser()
    .newContext({ storageState: await page.context().storageState(), viewport: { width: 393, height: 852 } });
  const p = await phoneCtx.newPage();
  try {
    await p.goto(origin + '/', { waitUntil: 'load' });
    const got = await waitForText(p, /[1-9]\d* sessions?/, 25000);
    log(got, 'the phone page inherits the saved hub', ((await bodyText(p)).match(/(\d+) sessions?/) || ['?'])[0]);

    // --- the first screen is the transcript, not the list -------------------
    const hint = await waitForText(p, /Tap Sessions to pick one\./, 10000);
    const rowsAway = (await rowTitles(p)).length === 0;
    const groupsAway = !(await hasLine(p, 'Working', 1200));
    log(hint && rowsAway && groupsAway, 'the phone opens with the column away', `${(await rowTitles(p)).length} row(s)`);
    log(!/Choose one on the left\./.test(await bodyText(p)), 'the hint names the button, not the missing left side');
    log((await shownText(p, 'Sessions')) === 1, 'the header has the toggle');
    // The count lives in the header, not the column: it stays, by design
    // (M78-B15 §5.4).
    log(/[1-9]\d* sessions?/.test(await bodyText(p)), 'the count still says how much is behind the button');

    // --- pressing it opens the column, and the hint follows -----------------
    // Nothing here names a session: this shard runs against the fixture (one
    // scripted row) and against a real agent (hundreds), so the criterion is
    // "a row and one of the group headers are on screen", not a title.
    const anyGroup = async () =>
      (await hasLine(p, 'Needs you', 80)) ||
      (await hasLine(p, 'Working', 80)) ||
      (await hasLine(p, 'Done', 80)) ||
      (await hasLine(p, 'Idle', 80));
    await press(p, 'Sessions');
    let rowIn = false;
    let grouped = false;
    {
      const until = Date.now() + 10000;
      while (Date.now() < until) {
        if ((await rowTitles(p)).length > 0 && (await anyGroup())) {
          rowIn = true;
          grouped = true;
          break;
        }
        await p.waitForTimeout(200);
      }
    }
    log(rowIn && grouped, 'the toggle brings the list and its groups in', `${(await rowTitles(p)).length} row(s)`);
    log(
      await waitGone(p, /Tap Sessions to pick one\./, 5000),
      'the hint stops pointing at the button once the list is there',
    );

    // --- picking a row puts the list away and shows the transcript ----------
    const clicked = await pressRow(p);
    // The picker goes when a transcript takes its place — the same signal the
    // wide-window pass uses, and one no backend can fake.
    const read = await waitGone(p, /Choose one on the left\./, 15000);
    const rowsOut = (await rowTitles(p)).length === 0;
    const groupsOut = !(await hasLine(p, 'Working', 1500));
    log(read && rowsOut && groupsOut, 'picking a row reads it and puts the list away', clicked.slice(0, 40));
    log((await shownText(p, 'Sessions')) === 1, 'the toggle is still there to bring the list back');
  } finally {
    await phoneCtx.close().catch(() => {});
  }
}
