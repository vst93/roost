// The scripted-hub pass (--fake-hub): a turn standing still is the only way to
// reach the approval panel, the clarify form and Stop in a browser, and a
// socket reset is the only way to see the feed reconnect. The assertions are on
// the wire (GET /__fake/state), not on the pixels. Moved verbatim out of
// scripts/web-smoke.mjs (M79-S5).
export async function panel(ctx) {
const {
  page, log, seen, responses, netNoise, approvalAnswers, appLogs, pageErrors, consoleErrors,
  hubCaps, primaryExpands, sessionText,
  browserHub, token, origin, agents, servedAgents, fakeHub, fakeSecond, hermesURL,
  turnMarker, approvalScan, approvalAllow, clarifyScan, hub, proxy, hubPort, webPort, repo, webDir,
  bodyText, waitForText, waitGone, hasLine, press, pressLabel, pressRow, pressAgent,
  pressFold, foldLabels, hubJSON,
} = ctx;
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
    ctx.flags.brokeSockets = true;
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

}
