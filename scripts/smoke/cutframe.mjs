// A frame cut in half, in a real browser (--fake-hub; M101-T4).
//
// M100-T3 fixed a real defect in app/live.go: the client advanced its resume
// point on the `id:` line of a frame, while the hub writes `id:` before the
// body. An RST between the two lines made the reconnect say "I have 7", the hub
// replayed 8 onwards, and frame 7 was gone for good. The Go case
// (TestALostFrameIsNotSkippedByItsOwnID) pins the parser; the browser could not
// reach it at all, because the proxy could only reset a whole socket — an RST
// *between* frames proves the client resumes, never that it refuses to claim a
// frame it never received. That gap was recorded as 盲区 1 in M100-T3 §5.
//
// lib.mjs's armCut() is the missing half: the proxy forwards the hub's bytes up
// to and including the next `id: N` line and then resets. The criteria below are
// the hub's own facts, not this file's arithmetic:
//
//   * the cut really happened at an id line, and that id was never completed;
//   * the reconnect's Last-Event-ID is the last frame that *completed* — not the
//     id the client was told about;
//   * the frame that was cut still reaches the panel, from the hub's ring.
//
// The second line is the defect: a client that claims the cut frame asks for the
// id after it, and the third line then fails with nothing on screen.
export async function cutframe(ctx) {
  const {
    page, log, seen, hubPort, origin, fakeHub, proxy, bodyText, waitForText, hasLine,
  } = ctx;
  // Only the scripted-hub run mounts the proxy, and the cut needs frames the
  // fixture can mint on demand.
  if (!fakeHub || !proxy) return;

  const post = async (p, body) =>
    (
      await fetch(`http://127.0.0.1:${hubPort}${p}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      })
    ).json();
  const fakeState = async () => (await fetch(`http://127.0.0.1:${hubPort}/__fake/state`)).json();
  const approvalsReads = () => seen.filter((r) => /\/approvals$/.test(r.url)).length;

  // A page of this section's own, opened the way a person would: the saved hub
  // travels with storageState, so this is a second window on the same hub with
  // no sockets from the sections above. That matters because Chromium keeps an
  // abandoned socket open and the hub keeps pushing to the subscription behind
  // it: a cut on one of those breaks a stream nobody reads, and every assertion
  // below would then be about the wrong connection (M101-T4 §3).
  // The feed count before this page exists: every connection the sections above
  // left behind has a smaller number, so `after` is exactly "this page's feed".
  const baseFeeds = proxy.feedResumes().length;
  const ownCtx = await page
    .context()
    .browser()
    .newContext({ storageState: await page.context().storageState(), viewport: { width: 1280, height: 860 } });
  const own = await ownCtx.newPage();
  try {
    await own.goto(origin + '/', { waitUntil: 'load' });
    const alive = await waitForText(own, /[1-9]\d* sessions?/, 25000);
    log(alive, 'a window of this section owns the hub it is about to lose');

    // The cut is tied to the frame this run is about to emit (`req-cut`) and to
    // a feed opened after this page was born: the page's own connection, never a
    // leftover (see the comment above).
    const markEvents = baseFeeds;
    const markApprovals = approvalsReads();
    const armed = proxy.armCut('req-cut', { after: markEvents, timeoutMs: 25000 });

    // The window must be on the feed before anything is worth cutting: an armed
    // cut with no connection would sit until its timeout and prove nothing. Both
    // witnesses are asked — the hub's subscriber count and the proxy's own view
    // of a feed opened after this page was born.
    let subscribed = false;
    let ownFeed = 0;
    for (const until = Date.now() + 20000; Date.now() < until; ) {
      const fresh = proxy.feedResumes().slice(baseFeeds).filter((v) => v !== undefined);
      if ((await fakeState()).subscribers > 0 && fresh.length > 0) {
        subscribed = true;
        ownFeed = fresh.length;
        break;
      }
      await own.waitForTimeout(150);
    }
    log(
      subscribed,
      'the window is on the feed before the cut is armed',
      `${ownFeed} feed connection(s) opened by this page`,
    );

    // One frame that must land whole first. Without it the page's resume point
    // is empty, and asking for a fresh stream after the cut is the *correct*
    // behaviour — the defect this section exists for needs a completed frame to
    // resume from (and a hub that can replay after it).
    const first = await post('/__fake/emit', { what: 'status', status: 'working' });
    log(first.subscribers > 0, 'a frame lands whole before the cut is armed', `${first.subscribers} subscriber(s)`);
    log(await hasLine(own, 'Working'), 'the window applied that frame', 'the row says Working');

    // The frame to cut. A blocked request is the one frame whose absence is
    // visible twice: no card on screen, and no /approvals read behind it.
    const emitted = await post('/__fake/emit', {
      what: 'blocked',
      request_id: 'req-cut',
      prompt: 'approve: rotate the signing key',
    });
    log(emitted.emitted?.type === 'status', 'the fixture pushed the frame that is about to be cut', `id of the request: ${emitted.emitted?.request_id || 'req-cut'}`);
    const cut = await armed;
    log(
      !cut.timedOut && cut.cutID !== '',
      'the proxy cut the socket on an id line, not between frames',
      cut.timedOut ? 'no id line arrived in 25 s' : `cut after "id: ${cut.cutID}", last complete frame ${cut.lastCompleteID || '(none)'}`,
    );
    log(
      cut.cutID !== '' && cut.cutID !== cut.lastCompleteID,
      'the frame whose id the client was told about was never completed',
      `told ${cut.cutID}, complete ${cut.lastCompleteID || '(none)'}`,
    );

    // The reconnect: the app retries on its own (1 s, then 2, 4 …), and the
    // first feed request that arrives afterwards carries the resume point.
    let resume = '';
    for (const until = Date.now() + 30000; Date.now() < until; ) {
      const seenResumes = proxy.feedResumes().slice(markEvents);
      const withID = seenResumes.filter((v) => /^\d+$/.test(v));
      if (withID.length) {
        resume = withID[0];
        break;
      }
      await own.waitForTimeout(150);
    }
    const attempts = proxy.feedResumes().slice(markEvents);
    log(
      attempts.length > 0,
      'the window reconnected by itself after the cut',
      `${markEvents} → ${proxy.feedResumes().length} feed connection(s)${attempts.length ? `: ${attempts.map((v) => v || '(fresh)').join(', ')}` : ''}`,
    );

    // The defect, stated as one line: the resume point is the last frame that
    // finished, so the hub is asked for the frame that was cut — not for the one
    // after it.
    log(
      resume !== '' && resume === (cut.lastCompleteID || '0'),
      'the reconnect asked from the last complete frame, not from the id of the cut one',
      resume === '' ? 'no Last-Event-ID was sent' : `Last-Event-ID: ${resume} (cut frame was ${cut.cutID})`,
    );
    log(
      resume !== '' && resume !== cut.cutID,
      'the client did not claim the frame it never received',
      `asked from ${resume || '(none)'}, cut at ${cut.cutID}`,
    );

  // And the consequence: the frame the hub still held is replayed, so the card
  // the person was never shown appears. A client that claimed the cut id asks
  // for the gap *after* it and this fails with nothing on screen.
    const arrived = await waitForText(own, /approval · req-cut/, 20000);
    log(arrived, 'the frame that was cut still reached the panel', arrived ? '' : (await bodyText(own)).slice(-200));
    log(
      await waitForText(own, /rotate the signing key/, 10000),
      "with the agent's own words for it",
    );
    // The panel read the agent rather than painting a replay: the card is a
    // request the fixture really holds.
    log(
      approvalsReads() > markApprovals,
      'the replayed frame carried a request id, so the panel read /approvals',
      `${markApprovals} → ${approvalsReads()} read(s)`,
    );
    log(
      (await fakeState()).pending.some((p) => p.request_id === 'req-cut'),
      "the request is the agent's own, not painted by the client",
    );

    // Control: the resumed connection is a live feed, not a one-off replay.
    const after = await post('/__fake/emit', { what: 'status', status: 'done' });
    log(after.subscribers > 0, 'the feed is subscribed again after the cut', `${after.subscribers} subscriber(s)`);
    // The cut is this run's own doing, so its noise is too. A chunked response
    // that ends mid-frame is exactly what a reset produces, and Chromium says so
    // at error level; the runner counts console errors as failures, so the one
    // line this section created is moved to the noise the run admits to — by
    // matching the message, never by clearing the list (M101-T4 §4).
    await own.waitForTimeout(1200);
    const ownNoise = ctx.consoleErrors.filter((t) => /ERR_INVALID_CHUNKED_ENCODING/.test(t));
    for (const line of ownNoise) {
      ctx.consoleErrors.splice(ctx.consoleErrors.indexOf(line), 1);
      ctx.netNoise.push(line);
    }
    log(
      ownNoise.length === 0 || ctx.flags.brokeSockets,
      'the console error the cut caused is counted as this run\'s noise',
      `${ownNoise.length} line(s)`,
    );
  } finally {
    await ownCtx.close().catch(() => {});
  }

  // The resets here are this run's own doing, exactly like panel.mjs's: the
  // runner allows the network noise they create only when a shard says so.
  ctx.flags.brokeSockets = true;
}
