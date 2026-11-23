// The hub's other adapters and the search field (--agents a,b): the prefixed
// paths through CORS, the agent row, and the 501 the hub answers for an adapter
// with no index. Moved verbatim out of scripts/web-smoke.mjs (M79-S5).
export async function agents(ctx) {
const {
  page, log, seen, responses, netNoise, approvalAnswers, appLogs, pageErrors, consoleErrors,
  hubCaps, primaryExpands, sessionText, noPushTag,
  browserHub, token, origin, agents, servedAgents, fakeHub, fakeSecond, hermesURL,
  turnMarker, approvalScan, approvalAllow, clarifyScan, hub, proxy, hubPort, webPort, repo, webDir,
  bodyText, waitForText, waitGone, hasLine, press, pressLabel, pressRow, pressAgent,
  pressFold, foldLabels, hubJSON,
} = ctx;

  // readableSession returns {id,title} of the first of this agent's listed
  // sessions the hub can actually read (M92-S9). A listed session may have no
  // body — Claude Code writes history.jsonl before, and sometimes without, a
  // transcript — and the hub answers that 404 not_found. One probe per id, so a
  // long list costs a handful of reads; no title means there is no row to press.
  async function readableSession(name) {
    const list = await hubJSON(`/api/v1/agents/${name}/sessions`);
    if (list.status !== 200) return null;
    let parsed;
    try {
      parsed = JSON.parse(list.body);
    } catch {
      return null;
    }
    const sessions = Array.isArray(parsed) ? parsed : parsed.sessions || [];
    for (const s of sessions.slice(0, 8)) {
      if (!s.id || !s.title) continue;
      const read = await hubJSON(`/api/v1/agents/${name}/sessions/${encodeURIComponent(s.id)}/transcript?limit=1`);
      if (read.status === 200) return { id: s.id, title: s.title };
    }
    return null;
  }

  // pressRowTitled presses the row whose title line starts with `title`. The
  // sidebar cuts long titles, so only the first 16 runes are compared.
  async function pressRowTitled(page, title) {
    const want = [...String(title).trim()].slice(0, 16).join('');
    if (!want) return '';
    return page.evaluate((want) => {
      for (const el of document.querySelectorAll('div[role=button], button[role=button]')) {
        const t = el.textContent.trim().split('\n')[0].trim();
        if (!t || !t.startsWith(want)) continue;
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
    }, want);
  }
  // escapeRe is the shard's own: two assertions below compare a string the hub
  // returned with the pixels, and the hub's sentences contain punctuation.
  const escapeRe = (s) => String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

  // --- the hub's other adapters, and the search field, driven for real ------
  // M20-H11 (agent switch) and M23-S2 (search) shipped with uitest-only proof.
  // The browser adds what a fake host cannot: the prefixed paths through CORS,
  // the field's Enter key, and the 501 the hub answers for an adapter with no
  // index. A hub started with one --agent skips this section.
  //
  // M98-S15: the list read here is what the hub really serves, not the --agents
  // flags. In the fixture mode the flags stay at their default ('codex') while
  // the hub serves fake/other, so the old `agents.length > 1` skipped this whole
  // section in the one mode a runner can start without a real agent — the very
  // section that says whether the search field has an index behind it. Real runs
  // are unchanged: servedAgents *is* the --agents list there.
  const list = servedAgents.length ? servedAgents : agents;
  if (list.length > 1) {
    const codexCount = (sessionText.match(/(\d+) sessions?/) || [])[1] || '';
    const primary = list[0];
    const other = list[list.length - 1];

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

    // And the list on screen is that agent's, not the old rows over new data.
    // The count is *not* the criterion: the fixture's two agents own one session
    // each, so `1 vs 1` could never say "replaced" and this assertion would fail
    // in the one mode that runs without a real agent (M98-S15). The title is the
    // fact that changes.
    const otherTitle = await hubJSON(`/api/v1/agents/${other}/sessions`).then((r) => {
      try {
        const parsed = JSON.parse(r.body);
        const rows = Array.isArray(parsed) ? parsed : parsed.sessions || [];
        return String(rows[0]?.title || '');
      } catch {
        return '';
      }
    });
    // The sidebar cuts long titles, so only the first runes are compared.
    const shortTitle = [...otherTitle.trim()].slice(0, 12).join('');
    const otherListed = shortTitle ? await waitForText(page, new RegExp(escapeRe(shortTitle)), 20000) : false;
    log(otherListed, `the other agent's own session replaced the list`, `${other}: ${otherTitle || '(no title in the hub answer)'}`);
    // M96-S13: whether there is a stream to reopen is the other agent's own
    // answer. codex and claude have no event subscription, so that hub's feed
    // can only heartbeat — the window closes it and the tag says so. (The
    // startup connect may still open one before the answer lands; what must not
    // happen is holding it.)
    if (hubCaps.get(other)?.watch === true) {
      log(
        seen.some((r) => r.status === 200 && r.url.includes(`/api/v1/agents/${other}/events`)),
        'the live stream reopened on the other agent',
      );
    } else {
      log(
        (await bodyText(page)).includes(noPushTag),
        `the tag says ${other} does not push`,
        `wanted "${noPushTag}"`,
      );
    }

    // A transcript on the prefixed path: the same CORS + bearer route as the
    // bare one, but through a name. M92-S9: a session the adapter *lists* may
    // have no body at all — Claude Code writes history.jsonl before, and
    // sometimes without, a transcript, so the hub answers 404 not_found for it
    // (17 of the 18 sessions in the ~/.claude this was found on). Pressing such
    // a row here would test that error path, not the prefixed read this block
    // is about, and its 404 would show up below as an unexpected refusal. Ask
    // the hub which listed session it can actually read, then press that row.
    if (switched) {
      await page.waitForTimeout(500);
      const readable = await readableSession(other);
      const markT = seen.length;
      const rowT = readable ? await pressRowTitled(page, readable.title) : await pressRow(page);
      let transcript = false;
      const untilT = Date.now() + 20000;
      while (Date.now() < untilT) {
        if (seen.slice(markT).some((r) => r.status === 200 && r.url.includes(`/agents/${other}/`) && r.url.includes('/transcript'))) {
          transcript = true;
          break;
        }
        await page.waitForTimeout(150);
      }
      log(
        transcript,
        `a ${other} session opens over its own prefix`,
        `${rowT.slice(0, 40)}${readable ? '' : ' (no listed session has a body)'}`,
      );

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
      // M98-S15: a 200 alone only says the route answered. What the index
      // returned has to be on screen, or the field is a request that ends in
      // nothing. The snippet is the fixture's own line (it contains the query),
      // so this compares the index's words with the pixels instead of comparing
      // both with a copy in this file.
      if (asked?.status === 200) {
        const answer = await hubJSON(`/api/v1/agents/${other}/search?q=roost`);
        let snippet = '';
        try {
          const parsed = JSON.parse(answer.body);
          snippet = String((parsed.hits || [])[0]?.snippet || '').trim();
        } catch {}
        // The found line is clipped to two lines in a narrow row, so the
        // comparison is the snippet's first runes — the part no clip can cut.
        const shortSnippet = [...snippet].slice(0, 24).join('');
        const shown = shortSnippet ? await waitForText(page, new RegExp(escapeRe(shortSnippet)), 6000) : false;
        log(shown, 'the hit the index returned is on screen', snippet || '(the index returned no snippet)');
        if (!shown) {
          const same = await hubJSON(asked.url.replace(/^https?:\/\/[^/]+/, ''));
          console.log('--- search url:', asked.url, '\n--- same answer:', same.status, String(same.body).slice(0, 300), '\n--- search body:', (await bodyText(page)).slice(0, 1800).replace(/\n/g, ' | '));
        }
      }
    } else if (hasField) {
      // M91-S8: the hub already answered `search:false` for this agent in
      // /api/v1/agents, so the field is inert *before* anyone types — same
      // words as the 501, minus the round trip. Nothing may be sent, which is
      // what makes this branch different from the press-time one it replaced.
      const markS = seen.length;
      const said = await waitForText(page, /This channel has no search index\./);
      log(said, 'no index is said in the UI\'s own words, before a press');
      log(await field.isDisabled(), 'the field is in place but inert');
      const asked = seen.slice(markS).find((r) => r.url.includes(`/api/v1/agents/${other}/search`));
      log(!asked, 'the window did not ask an index the hub had already refused', asked ? `HTTP ${asked.status}` : 'no request');
    }

    // Switching back proves the switch is reversible. The app asks for the
    // primary by name (`/agents/<primary>/…`), which the hub serves too — the bare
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
    netNoise.length === 0 || ctx.flags.brokeSockets,
    'the only network errors were the resets this run created',
    `${netNoise.length} line(s)`,
  );
}
