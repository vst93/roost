// The generic browser pass: the settings panel's Hub section, the session list,
// a transcript, the whole tool body, and the "Full output" switch — all against
// whatever hub the runner started (a real local adapter, or scripts/fakehub).
// Moved verbatim out of scripts/web-smoke.mjs (M79-S5).
//
export async function browser(ctx) {
const {
  page, log, seen, responses, netNoise, approvalAnswers, appLogs, pageErrors, consoleErrors,
  hubCaps, primaryExpands, sessionText, noPushTag,
  browserHub, token, origin, agents, servedAgents, fakeHub, fakeSecond, hermesURL,
  turnMarker, approvalScan, approvalAllow, clarifyScan, hub, proxy, hubPort, webPort, repo, webDir,
  bodyText, waitForText, waitGone, hasLine, press, pressLabel, pressRow, pressAgent,
  pressFold, foldLabels, hubJSON,
} = ctx;
  // --- the settings panel's Hub section, driven as a user would ---
  await press(page, 'Settings');
  const hubField = page.locator('input.asuka-field').nth(0);
  const tokenField = page.locator('input.asuka-field').nth(1);
  log((await hubField.count()) > 0 && (await tokenField.count()) > 0, 'settings shows Hub URL + Token fields');

  await hubField.fill(browserHub);
  await tokenField.fill(token);
  if (process.env.SMOKE_DEBUG) console.log('--- fields:', JSON.stringify(await page.evaluate(()=>[...document.querySelectorAll('input')].map(e=>e.value))), 'wanted token', JSON.stringify(token), 'hub', browserHub);
  await press(page, 'Save');
  await page.waitForTimeout(400);
  // Save may close the panel on its own; Done is only there if it did not.
  //
  // The Done word is a `.asuka-button-title` (it is a GlyphLabel), not a
  // `.asuka-text`: the check only knew the latter, so the panel was never closed
  // and every later criterion read the settings page instead of the list
  // (M234-B1). Both are accepted here because the shape is the framework's, not
  // this test's.
  if (process.env.SMOKE_DEBUG) console.log('--- after save:', JSON.stringify((await bodyText(page)).slice(0, 400)));
  if (await page.locator('.asuka-text, .asuka-button-title', { hasText: /^Done$/ }).count()) {
    await press(page, 'Done').catch(() => {});
  }
  if (process.env.SMOKE_DEBUG) console.log('--- after done:', JSON.stringify((await bodyText(page)).slice(0, 400)));

  // --- the hub's answer, through CORS, in the browser ---
  const sessions = await waitForText(page, /[1-9]\d* sessions?/, 20000);
  const text = await bodyText(page);
  // The agent shard reports "the other agent's sessions replaced the list" against
  // the count this first read showed, so it travels with the run (M79-S5).
  ctx.sessionText = text;
  log(sessions, 'sessions arrived over the hub (CORS + bearer)', (text.match(/(\d+) sessions?/) || ['?'])[0]);
  // "the connect guidance is gone" used to be read as the absence of the string
  // `Set a hub to continue`. That wording has not existed since M170-R1 rewrote
  // the window, so the criterion was a tautology that could never fail (and hid
  // a real failure: the panel being open). The claim is the same one, read from
  // the screen that makes it now: the list drew its count, and no failure
  // sentence is beside it.
  log(
    !/Hub unreachable|Token rejected|invalid session list|no sessions loaded/i.test(text),
    'the window shows no connect failure after Save',
  );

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
  //
  // M96-S13: whether the first one *stays* is the hub's answer. `watch` in
  // /api/v1/agents is per adapter: scripts/fakehub has a watcher behind it,
  // `serve --agent codex` does not (codex has no event subscription), so that
  // hub's /events can only carry heartbeats. The window used to hold the socket
  // open forever and look healthy while every status froze; now it closes it and
  // says `(no push)` on the channel tag. The startup connect still opens one
  // stream before the answer lands — that is the honest cost of not making the
  // feed wait on a question an older hub may never answer.
  const eventsReads = () => seen.filter((r) => r.url.includes('/api/v1/events')).length;
  const pushes = hubCaps.get(agents[0])?.watch !== false;
  if (pushes) {
    log(
      seen.some((r) => r.url.includes('/api/v1/events') && r.status === 200),
      'live SSE stream opened (200 on /api/v1/events)',
      seen.filter((r) => r.url.includes('/events')).map((r) => r.status).join(','),
    );
    log(!(await bodyText(page)).includes(noPushTag), 'the tag claims no limitation — this agent pushes');
  } else {
    const before = eventsReads();
    await page.waitForTimeout(1500);
    log(
      eventsReads() === before,
      'no stream is held open on a channel whose agent has no push feed',
      `${before} → ${eventsReads()} /events request(s)`,
    );
    log((await bodyText(page)).includes(noPushTag), 'the tag says the channel does not push', `wanted "${noPushTag}"`);
  }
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
      // The heading is the block's own count (app/locales: "{name} · {count}
      // characters"). It used to be read as "output · 6,611 chars", which the
      // window has not said since M170-R1 — so this criterion was red on a block
      // that was on screen, with the tail included (M234-B1). The number is the
      // fixture's (scripts/fakehub: 600 lines of "0123456789\n" + the tail).
      heading = /terminal · 6611 characters/.test(text);
      if (whole && heading) break;
      await page.waitForTimeout(150);
    }
    log(whole, 'the unfolded block holds the whole body, tail included');
    log(heading, 'the heading states the body size in characters', 'wanted "terminal · 6611 characters"');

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

}
