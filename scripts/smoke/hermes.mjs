// The password-gated Hermes pass (--hermes-url): that the hub reached a gated
// service with an account rather than a pasted token, that the feed upgraded
// with a ticket, and the real-turn / approval / clarify scans that need a real
// model behind the browser. The login itself is judged by scripts/web-hermes.sh
// from the server's own audit log. Moved verbatim out of scripts/web-smoke.mjs
// (M79-S5).
export async function hermes(ctx) {
const {
  page, log, seen, responses, netNoise, approvalAnswers, appLogs, pageErrors, consoleErrors,
  hubCaps, primaryExpands, sessionText,
  browserHub, token, origin, agents, servedAgents, fakeHub, fakeSecond, hermesURL,
  turnMarker, approvalScan, approvalAllow, clarifyScan, hub, proxy, hubPort, webPort, repo, webDir,
  bodyText, waitForText, waitGone, hasLine, press, pressLabel, pressRow, pressAgent,
  pressFold, foldLabels, hubJSON,
} = ctx;
  // --- a real, password-gated Hermes behind the browser (--hermes-url) ------
  // Everything above already ran against it: that session list and transcript
  // *are* this instance's data, fetched by the browser through the hub. What
  // this section adds is the part the generic flow cannot see — that the hub
  // reached a gated service with an account (not a token it was told to paste)
  // and that the feed upgraded with a ticket instead of a person's access token
  // in a URL (M51-H23 §5.2). The login itself is checked by the caller from the
  // server's own audit log (scripts/web-hermes.sh).
  if (hermesURL) {
    const banner = hub.out.join('');
    log(
      /^hermes: .*auth password, account from /m.test(banner),
      'the hub adopted the account + password mode, not a session token',
      (banner.match(/^hermes: .*$/m) || [''])[0],
    );
    log(
      !/no Hermes (token|credential) configured/.test(banner),
      'the hub did not warn about a credential it does not need',
    );
    log(
      seen.some((r) => r.method === 'GET' && /\/api\/v1\/sessions$/.test(r.url) && r.status === 200),
      'the gated instance answered the session read after the login',
      seen.filter((r) => /\/api\/v1\/sessions$/.test(r.url)).map((r) => `${r.method} ${r.status}`).join(','),
    );
    log(
      !seen.some((r) => r.status === 401 || r.status === 403),
      'nothing was refused while the browser read the gated instance',
      seen.filter((r) => r.status === 401 || r.status === 403).map((r) => `${r.status} ${r.url}`).join(' | '),
    );

    // --- one real turn, typed and sent by the browser (M63-H33) ------------
    // Every earlier browser *write* went to scripts/fakehub; every real-service
    // turn went through the CLI. This is the seam: keystrokes in the composer →
    // POST /api/v1/sessions → the hub's own write path → the gated service → the
    // answer back in the transcript. A turn is where an access token would leak
    // if the write path were wrong (it must go over the ticket-bound feed).
    const isCreate = (r) => r.method === 'POST' && /\/api\/v1\/sessions$/.test(r.url);
    if (turnMarker) {
      const markTurn = seen.length;
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      const fields = await page.locator('textarea.asuka-field').count();
      log(fields > 0, 'New session leaves a field to type in', `${fields} multiline field(s)`);
      const question = `reply with exactly this word and nothing else: ${turnMarker}`;
      await composer.fill(question);
      const typed = await composer.inputValue();
      log(typed === question, 'the composer holds what was typed', `${typed.length} chars`);
      const occurrences = async () => {
        const t = await bodyText(page);
        return t.split(turnMarker).length - 1;
      };
      await pressLabel(page, 'Send');
      // Both directions of the "sending" line are checked: it must appear while
      // the turn runs (so the check below is not vacuous) and be gone at the end.
      let sawSending = false;
      for (const until = Date.now() + 5000; Date.now() < until; ) {
        if (/Sending…/.test(await bodyText(page))) { sawSending = true; break; }
        await page.waitForTimeout(100);
      }
      log(sawSending, 'the composer said it was sending');
      // A turn is a model call: wait for the answer, not for a fixed sleep. The
      // question is already on screen (the composer's own live bubble), so the
      // second occurrence can only be the service's reply.
      let count = 0;
      const asked = Date.now();
      // A refused write is an answer too: waiting out the full turn budget after
      // the hub already said "no" only makes a failure slow (M63-H33 §3: the
      // mutation run sat here for 180s with nothing to wait for).
      const writeRefused = () =>
        seen.slice(markTurn).some((r) => isCreate(r) && r.status >= 400);
      for (const until = Date.now() + 180000; Date.now() < until; ) {
        count = await occurrences();
        if (count >= 2 || writeRefused()) break;
        await page.waitForTimeout(500);
      }
      log(
        count >= 2,
        'the answer came back and landed in the transcript',
        `${count} occurrence(s) of ${turnMarker} after ${Math.round((Date.now() - asked) / 1000)}s`,
      );
      const posts = seen.slice(markTurn).filter(isCreate);
      log(
        posts.some((r) => r.status === 201),
        'the browser created the session over POST /api/v1/sessions',
        posts.map((r) => `${r.method} ${r.status}`).join(',') || 'no write was made',
      );
      const after = await bodyText(page);
      log(!/Sending…/.test(after), 'the turn finished: the field is not still sending');
      log(
        !seen.slice(markTurn).some((r) => r.status === 401 || r.status === 403),
        'the write was never refused',
        seen.slice(markTurn).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
      );
    }
  }
}
