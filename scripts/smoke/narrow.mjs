// The one-screen rule, in a real browser.
//
// `app/theme/theme.asuka`'s `split()` is the contract: at 720 points and wider
// the list and the transcript are two panes on screen at once; below that there
// is one screen at a time, and opening a row replaces the list with the
// transcript (with Back to go the other way). `theme.split()` has a Go-side test
// on the fake host, which reads the node tree and has no layout engine — so the
// only place this can be seen is a browser with a real viewport.
//
// What this shard used to assert (M78-B15, 2026-11): a "Tap Sessions to pick one."
// hint and a header toggle that opened the column. That layout has not existed
// since M170-R1 rewrote the window for Asuka v0.2 — the shard was written against
// Go views that no longer ship, so three of its criteria could not pass on any
// build (M234-B1). The claims below are the ones the current window makes.
export async function narrow(ctx) {
  const {
    page, log, origin, servedAgents, bodyText, waitForText, waitGone, press, pressRow, hasLine,
  } = ctx;

  // A row is the card whose text *starts with its own title button's text* and
  // carries one meta line. Requiring the prefix is what keeps a pressable high in
  // the tree (the header's Settings, whose parent is the whole window) from
  // passing as a row: the window's text contains a meta line too (M234-B1).
  const rowTitles = (pg) =>
    pg.evaluate(() => {
      const out = [];
      for (const el of document.querySelectorAll('button[role=button]')) {
        const own = el.textContent.trim();
        const card = el.parentElement;
        const text = (card ? card.textContent : own).replace(/\n/g, ' ').trim();
        if (!own || !text.startsWith(own)) continue;
        if (!/ · \d+ messages?\b/.test(text)) continue;
        const r = el.getBoundingClientRect();
        if (r.width <= 0 || r.height <= 0) continue;
        out.push(own);
      }
      return out;
    });

  const shownText = (pg, wanted) =>
    pg.evaluate(
      (w) =>
        [...document.querySelectorAll('.asuka-text, .asuka-button-title, .asuka-bar-title')].filter(
          (e) => e.textContent.trim() === w && e.getBoundingClientRect().width > 0,
        ).length,
      wanted,
    );

  // --- the wide window: two panes, both on screen at once -------------------
  // The criterion is the pair, not either one alone: a list with no transcript
  // pane is the phone, and a transcript with no list is the phone after a press.
  // The transcript pane is read by its own Back button, which only it draws —
  // the run's page already has a session open, so the empty-pane placeholder
  // ("Pick a session") is not the signal here (M234-B1).
  const wideRows = await rowTitles(page);
  const wideTranscript = (await shownText(page, 'Back to sessions')) === 1;
  log(
    wideRows.length > 0 && wideTranscript,
    'a wide window shows the list and the transcript pane at once',
    `${wideRows.length} row(s), transcript pane: ${wideTranscript}`,
  );

  // The saved hub travels with storageState, so this page is a phone that has
  // already been told where the hub is — no settings panel in the middle.
  const phoneCtx = await page
    .context()
    .browser()
    .newContext({ storageState: await page.context().storageState(), viewport: { width: 393, height: 852 }, locale: 'en-US' });
  const p = await phoneCtx.newPage();
  try {
    await p.goto(origin + '/', { waitUntil: 'load' });
    const got = await waitForText(p, /[1-9]\d* sessions?/, 25000);
    log(got, 'the phone page inherits the saved hub', ((await bodyText(p)).match(/(\d+) sessions?/) || ['?'])[0]);

    // --- one screen at a time: the list, and no transcript pane beside it ----
    // At 393 the window is below `split()`, so there is no second pane: the
    // placeholder that names a desk's empty right half must not be drawn (it
    // would be a sentence about a pane that is not on this screen).
    const phoneRows = await rowTitles(p);
    const phoneTranscript = (await shownText(p, 'Back to sessions')) === 1;
    log(
      phoneRows.length > 0 && !phoneTranscript,
      'a phone shows one screen, with no second pane',
      `${phoneRows.length} row(s), transcript pane: ${phoneTranscript}`,
    );
    // And the list is the screen: its group header is on it, in the window's own
    // words ("1 working" — the header is a count, app/app.asuka's BandLabel).
    log(
      /\d+ (working|done|need you|needs you)/.test(await bodyText(p)),
      'the phone screen carries the list and its groups',
    );

    // --- picking a row replaces the list with the transcript ----------------
    // The claim is a swap, not an addition: the transcript arrives (Back to
    // sessions, which only the transcript draws) *and* the rows leave. A window
    // that drew both would be the two-pane layout on a phone.
    const clicked = await pressRow(p);
    const read = await waitForText(p, /Back to sessions/, 15000);
    const rowsOut = (await rowTitles(p)).length === 0;
    log(read && rowsOut, 'picking a row replaces the list with the transcript', `${clicked.slice(0, 40)} · ${(await rowTitles(p)).length} row(s) left`);
    log((await shownText(p, 'Settings')) === 1, 'the header is still there on the transcript screen');

    // --- Back goes the other way --------------------------------------------
    await press(p, 'Back to sessions');
    const backRows = await rowTitles(p).then((r) => r.length);
    log(
      (await waitGone(p, /Back to sessions/, 10000)) && backRows > 0,
      'Back returns to the list',
      `${backRows} row(s)`,
    );
  } finally {
    await phoneCtx.close().catch(() => {});
  }
}
