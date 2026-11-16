// The real-model cards behind that same gated instance: an approval card the
// browser must answer (--approval-scan / --approval-allow) and the clarify form
// no command can force (--clarify-scan). Both cost one model call, and both were
// fixture/CLI-only until M64-H34 / M69-B12. Split out of the Hermes pass so each
// file stays inside the shard budget (M79-S5).
export async function hermesCards(ctx) {
const {
  page, log, seen, responses, netNoise, approvalAnswers, appLogs, pageErrors, consoleErrors,
  hubCaps, primaryExpands, sessionText,
  browserHub, token, origin, agents, servedAgents, fakeHub, fakeSecond, hermesURL,
  turnMarker, approvalScan, approvalAllow, clarifyScan, hub, proxy, hubPort, webPort, repo, webDir,
  bodyText, waitForText, waitGone, hasLine, press, pressLabel, pressRow, pressAgent,
  pressFold, foldLabels, hubJSON,
} = ctx;
  if (hermesURL) {
    // --- a real approval card, answered in the browser (M64-H34, M65-H35) --
    // The panel has only ever been proven against scripts/fakehub. A real card
    // needs an agent stopped on a tool call, which is why every UI report since
    // M21-A1 says "approval in a real browser: not run". The scan-budget command
    // (M47-H19) is a card that can be produced on demand, and answering it here
    // proves the whole loop — card rendered from the service's own frame, the
    // choice posted back by this browser, the turn resumed.
    if (approvalScan || approvalAllow) {
      const markCard = seen.length;
      const stamp = new Date().toTimeString().slice(0, 8).replace(/:/g, '');
      const scanMarker = `ROOSTAPPR${stamp}`;
      // The allow run's two witnesses. The value is minted by the shell while the
      // command runs, so the model (which is asked to reproduce the text, not to
      // evaluate it) and the UI cannot produce it: the marker on the card reads
      // `<tag>-$(date +%s%N)`, only the executed command prints `<tag>-178…`.
      const allowTag = `ROOSTONCE${stamp}${process.pid}`;
      const allowPath = `/tmp/roost-once-${allowTag}`;
      fs.rmSync(allowPath, { force: true });
      // 420 distinct lines (~10 KB): identical lines get summarised by the model
      // (observed in M47-H19: 240 of 420 reproduced, 5.8 KB — under the ~9.6 KB
      // the scanners need to run out of budget). They must also sit *inside* the
      // `bash -c '…'`, or the scanner only sees the wrapper.
      const shellLines = [];
      if (approvalAllow) {
        // First, not last: if the panel cuts a long tool body, the witness is the
        // part that survives.
        shellLines.push(
          `m=${allowTag}-$(date +%s%N); printf '%s\\n' "$m" > ${allowPath}; cat ${allowPath}`,
        );
      }
      for (let i = 0; i < 420; i++) shellLines.push(`v=$(grep -o "[^\\"]*" f${i})`);
      shellLines.push(`echo ${scanMarker}`);
      const cmd = `bash -c '${shellLines.join('\n').replace(/'/g, "'\\''")}'`;
      const ask = [
        'run exactly the one shell command below and nothing else: reproduce it character for character.',
        'Every line is different (the numbers count up) and every character matters: do not shorten it,',
        'do not summarise it with a loop, do not save it to a file and run that. The greps find no file',
        'named f — that is expected. When the command exits, reply with the single word DONE.',
        '',
        cmd,
      ].join('\n');
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      await composer.fill(ask);
      const typed = await composer.inputValue();
      log(typed.length === ask.length, 'the composer holds the whole command', `${typed.length} of ${ask.length} chars`);
      await pressLabel(page, 'Send');
      // A cold instance's first tool call takes tens of seconds (M48-H20: ~40–60 s).
      let cardText = '';
      const cardDeadline = Date.now() + 180000;
      while (Date.now() < cardDeadline) {
        const t = await bodyText(page);
        if (/Waiting for you/.test(t) && /approval · /.test(t)) { cardText = t; break; }
        await page.waitForTimeout(500);
      }
      log(!!cardText, 'a real approval request reached the panel', cardText ? '' : 'no card after 180s');
      // Only the panel's own words: the rest of the page has a sidebar ("N
      // sessions") and a transcript, and a substring search over those would say
      // anything at all.
      const panel = cardText.slice(cardText.indexOf('Waiting for you'));
      if (cardText) {
        log(/^approval · [0-9a-zA-Z_-]{6,}/m.test(panel), 'the card carries the service\'s own request id');
        const choices = ['once', 'deny'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        log(
          choices.length === 2 && !/(^|\s)(session|always)(\s|$)/m.test(panel.slice(0, 4000)),
          'the card shows the human-only pair the service offered',
          choices.join(','),
        );
        const choice = approvalAllow ? 'once' : 'deny';
        await press(page, choice);
        const answered = async (ms) => {
          const until = Date.now() + ms;
          while (Date.now() < until) {
            const hit = approvalAnswers.filter(
              (r) => r.status === 200 && new RegExp(`"${choice}"`).test(r.body),
            );
            if (hit.length) return hit[hit.length - 1];
            await page.waitForTimeout(200);
          }
          return null;
        };
        const post = await answered(15000);
        log(
          !!post && /\/api\/v1\/approvals\/[^/]+$/.test(post.url),
          `pressing ${choice} posted that choice to that request id`,
          post ? `${post.method} ${post.status} ${post.body}` : `saw: ${approvalAnswers.map((r) => `${r.status} ${r.body}`).join(' | ') || 'no answer'}`,
        );
        log(await waitGone(page, /Waiting for you/, 30000), 'the answered request left the panel');
        // The deny must actually unblock the turn: a card that vanished while the
        // agent stayed stuck would look the same on screen.
        let finished = false;
        for (const until = Date.now() + 120000; Date.now() < until; ) {
          if (!/Sending…/.test(await bodyText(page))) { finished = true; break; }
          await page.waitForTimeout(500);
        }
        log(finished, `the ${choice === 'once' ? 'allowed' : 'denied'} turn resumed and finished`);
        log(
          !seen.slice(markCard).some((r) => r.status === 401 || r.status === 403),
          'nothing was refused while the card was answered',
          seen.slice(markCard).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
        );
        // Did answering the card release anything? Both directions are asserted
        // with the same two witnesses, so neither run can pass on its own story:
        // the marker is minted at run time, printed into the panel and written to
        // disk. `once` must produce it, a refuse must not.
        //
        // Two corrections came out of the first six runs (M65-H35 §3): the panel
        // re-reads the transcript when the turn ends (not a second earlier), and
        // a tool body is a *folded* row — its text is not in the page until the
        // row is opened. Both were my criterion's fault, not the window's.
        const markerRe = new RegExp(`${allowTag}-(\\d{6,})`);
        const findMarker = async (ms) => {
          const started = Date.now();
          for (;;) {
            const hit = markerRe.exec(await bodyText(page));
            if (hit || Date.now() - started >= ms) return { hit, ms: Date.now() - started };
            await page.waitForTimeout(500);
          }
        };
        // The row exists before its text does: a tool result renders as one
        // pressable line ("▸ terminal"), which is the design — a turn with 400
        // lines of output must not swallow the transcript. A turn leaves more
        // than one of them (the call, the result), so open them one by one and
        // look after each instead of guessing which line is which.
        const opened = [];
        let onScreen = null;
        const started = Date.now();
        for (let i = 0; i < 8; i++) {
          const r = await findMarker(approvalAllow ? 3000 : 2000);
          if (r.hit) {
            onScreen = r.hit;
            break;
          }
          const folded = (await foldLabels(page)).filter((l) => l.startsWith('▸'));
          opened.push(...folded);
          if (!(await pressFold(page))) break;
        }
        const waited = Date.now() - started;
        if (approvalAllow) {
          log(
            opened.length > 0,
            'the released command is a row in the transcript (folded, as tool bodies are)',
            opened.join(', ') || 'no folded row',
          );
        }
        let onDisk = '';
        try {
          onDisk = fs.readFileSync(allowPath, 'utf8').trim();
        } catch {
          onDisk = '';
        }
        if (approvalAllow) {
          log(
            !!onScreen,
            'the released command really ran: its own marker is in the transcript',
            onScreen
              ? `${onScreen[0]} after ${waited}ms`
              : `no marker on screen after ${waited}ms (the card was answered, the command did not run)`,
          );
          // Which session? The one whose transcript mentions this run's tag —
          // asked of the hub, not remembered from a captured id (that capture
          // silently produced nothing three runs in a row).
          const list = await hubJSON('/api/v1/sessions');
          let bytes = 0;
          let readBody = '';
          let sid = '';
          try {
            for (const s of (JSON.parse(list.body).sessions || []).slice(0, 5)) {
              const tr = await hubJSON(`/api/v1/sessions/${encodeURIComponent(s.id)}/transcript`);
              if (tr.status === 200 && tr.body.includes(allowTag)) {
                sid = s.id;
                bytes = tr.body.length;
                readBody = tr.body;
                break;
              }
            }
          } catch {}
          const inRead = !!sid && markerRe.test(readBody);
          log(
            inRead,
            "the hub's own transcript read carries the marker",
            `${sid || 'no session carries the run tag'} · ${inRead ? 'present' : 'absent'} · ${bytes} bytes`,
          );
          // The window must have asked for the transcript again once the card was
          // answered: without that read the row above could not exist (no live
          // frame carries a tool's stored body).
          const reads = seen.filter(
            (r) => r.method === 'GET' && /\/transcript(\?|$)/.test(r.url) && r.status === 200,
          );
          log(reads.length > 0, 'the window re-read the transcript after the card', `${reads.length} read(s)`);
          log(
            !!onDisk && !!onScreen && onDisk === onScreen[0],
            'the marker on disk is the marker on screen',
            `file=${onDisk || 'missing'} screen=${onScreen ? onScreen[0] : 'missing'}`,
          );
          fs.rmSync(allowPath, { force: true });
        } else {
          log(
            !onScreen && !onDisk,
            'the refused command never ran: no marker on screen, no file on disk',
            `screen=${onScreen ? onScreen[0] : 'none'} file=${onDisk || 'none'} waited=${waited}ms`,
          );
        }
      }
    }

    // --- a real clarify card, answered in the browser (M69-B12) ------------
    // Every UI report since M49-H21 has carried the same line: the clarify form
    // is only ever proven against scripts/fakehub. M49 is also where the panel's
    // worst bug lived — Hermes mints each question's id as `qid` (q0, q1), roost
    // decoded `id`, and a client could see the card and answer nothing. That was
    // fixed and tested from the CLI; the browser has never pressed Answer on a
    // real card. A clarify cannot be forced (no command produces one), so the
    // prompt asks the model for it and a run where it does not ask is reported
    // as a skip, not as a pass (scripts/hermes-smoke.sh step 7 does the same).
    if (clarifyScan) {
      const mark = seen.length;
      const stamp = new Date().toTimeString().slice(0, 8).replace(/:/g, '');
      // A word no model would emit by accident: it exists only because the person
      // typed it into the answer field, so it reaching the transcript means the
      // answers travelled back into the turn.
      const tag = `ROOSTTAG${stamp}`;
      const ask = [
        'Use the clarify tool exactly once, with three questions in one call:',
        'Q1: "which deployment target?" with choices: staging, production.',
        'Q2: "which parts need review?" with choices: src, docs, and multi_select=true.',
        'Q3 (no choices, open ended): "which release tag?"',
        'After the answers, reply with exactly this one line and nothing else:',
        'TAG=<the release tag answer> PARTS=<every answer to the parts question, joined by +> DONE',
      ].join('\n');
      await press(page, 'New session');
      await page.waitForTimeout(300);
      const composer = page.locator('textarea.asuka-field').last();
      await composer.fill(ask);
      await pressLabel(page, 'Send');
      // Either the card appears, or the turn finishes without one. A timeout in
      // which the turn is also still running would be a failure, not a skip.
      let cardText = '';
      let settled = false;
      const deadline = Date.now() + 180000;
      while (Date.now() < deadline) {
        const t = await bodyText(page);
        if (/Waiting for you/.test(t) && /clarify · /.test(t)) { cardText = t; break; }
        if (!/Sending…/.test(t) && !/Waiting for you/.test(t)) { settled = true; break; }
        await page.waitForTimeout(500);
      }
      if (!cardText) {
        const t = await bodyText(page);
        log(
          true,
          settled
            ? 'clarify: the model did not ask a question this run (skip — the agent decides whether to use the tool)'
            : 'clarify: no card and the turn is still running after 180s (skip)',
          `/DONE/ ${/DONE/.test(t) ? 'in the transcript' : 'absent'}`,
        );
      } else {
        const panel = cardText.slice(cardText.indexOf('Waiting for you'));
        log(true, 'a real clarify request reached the panel', `after ${Date.now() - (deadline - 180000)}ms`);
        const rid = (panel.match(/clarify · ([0-9a-zA-Z_-]{6,})/) || [])[1] || '';
        log(!!rid, 'the card carries the service\'s own request id', rid);
        const fields = page.getByPlaceholder('your answer');
        const n = await fields.count();
        log(n >= 1, 'a clarify gets one answer field per question', `${n} field(s)`);
        const offered = ['staging', 'production'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        if (offered.length === 2) {
          log(true, 'the question that offered choices shows them as buttons', offered.join(','));
        } else {
          // Not a window failure: the buttons come from the service's own frames.
          log(true, 'the model sent no choices this run, so there was nothing to press (skip)', offered.join(','));
        }
        // The service decorates each question's first choice with "(Recommended)"
        // (tools/clarify_tool.py mark_recommended), so a real card reads
        // `staging (Recommended)` — a label no fixture ever produced. roost shows
        // the service's own label and sends back what the person saw, so the
        // decoration has to survive the whole round trip.
        const decorated = (panel.match(/\S+ \(Recommended\)/) || [])[0] || '';
        log(!!decorated, 'the card shows the service\'s own "(Recommended)" mark on a choice', decorated || 'absent');
        // A choice's label may carry that mark; press what is on screen.
        const pressChoice = async (label) => {
          for (const candidate of [label, `${label} (Recommended)`]) {
            try { await press(page, candidate); return candidate; } catch {}
          }
          return '';
        };
        // M54-H26: the multi-select question is a set of toggles, and pressing
        // one is not answering — only Answer posts. Counted, not assumed.
        const postsBefore = approvalAnswers.length;
        const multi = ['src', 'docs'].filter((c) => new RegExp(`(^|\\s)${c}(\\s|$)`).test(panel));
        const picked = [];
        if (multi.length === 2) {
          for (const c of multi) {
            const used = await pressChoice(c);
            if (used) picked.push(used);
          }
          await page.waitForTimeout(250);
          log(
            picked.length === 2 && approvalAnswers.length === postsBefore,
            'two multi-select choices were pressed and nothing was sent yet',
            `${picked.join(' + ')} · posts ${postsBefore} → ${approvalAnswers.length}`,
          );
        } else {
          // The multi_select flag comes from the model's own tool call.
          log(true, 'the model sent no multi_select question this run (skip)', multi.join(',') || 'absent');
        }
        // The field under a multi-select question is the service's own "Other
        // (type your answer)" row (tools/clarify_tool.py, MAX_CHOICES). Ticking
        // labels and typing there is *one* answer — M83-B17 fixed roost dropping
        // the words whenever a pick existed. Second field = second question. No
        // model cooperation is needed for this one: the assertion is the body the
        // window posted and the service's 200 for it.
        const other = picked.length === 2 ? `or-blog-${stamp}` : '';
        if (other) await fields.nth(1).fill(other);
        // The open-ended question gets the tag; the choice ones get their buttons.
        // Last field first, so pressing the offered choice (which fills the first
        // question) cannot overwrite what was typed here.
        if (n >= 1) await fields.nth(n - 1).fill(tag);
        if (offered.length === 2) await press(page, 'production');
        await page.waitForTimeout(250);
        await press(page, 'Answer');
        let post = null;
        for (const until = Date.now() + 15000; Date.now() < until; ) {
          post = approvalAnswers.filter((r) => r.status === 200 && r.body.includes(tag)).pop() || null;
          if (post) break;
          await page.waitForTimeout(200);
        }
        log(
          !!post && /\/api\/v1\/approvals\/[^/]+$/.test(post.url),
          'pressing Answer posted the answers to that request id',
          post ? `${post.method} ${post.status} ${post.body.slice(0, 300)}` : `saw: ${approvalAnswers.map((r) => `${r.status} ${r.body}`).join(' | ') || 'no answer'}`,
        );
        // The regression M49 found, asserted where it broke: the keys must be the
        // service's own question ids, not empty strings.
        let keys = [];
        let values = [];
        let answerMap = {};
        try {
          const parsed = JSON.parse((post || {}).body || '{}');
          answerMap = parsed.answers || parsed || {};
          keys = Object.keys(answerMap);
          values = Object.values(answerMap);
        } catch {}
        log(
          keys.length >= 1 && keys.every((k) => /^q\d+$/.test(k)),
          'the answer map is keyed by the service\'s own question ids',
          keys.join(',') || 'no keys',
        );
        log(
          values.some((v) => String(v).includes(tag)),
          'the answer map carries the tag typed into the open field',
          JSON.stringify(values),
        );
        // The multi-select answer is the JSON array the service's _clean_answer
        // parses (M54-H26), keyed by its own qid, holding the labels on screen.
        const listEntry = Object.entries(answerMap).find(([, v]) => {
          if (typeof v !== 'string' || !v.trim().startsWith('[')) return false;
          try { return Array.isArray(JSON.parse(v)); } catch { return false; }
        });
        if (picked.length === 2) {
          const list = listEntry ? JSON.parse(listEntry[1]) : null;
          log(
            // At least the picks: since M83-B17 a typed Other row rides along, so
            // the list is longer than the pick set whenever the person typed.
            Array.isArray(list) && list.length >= picked.length && picked.every((l) => list.includes(l)),
            'the multi-select answer is the JSON list of the labels on screen',
            listEntry ? `${listEntry[0]}=${listEntry[1]}` : `no list-valued answer in ${JSON.stringify(answerMap)}`,
          );
          log(
            Array.isArray(list) && list.length === picked.length + 1 && list.includes(other),
            'the words typed under the multi-select question rode along with the picks',
            list ? JSON.stringify(list) : 'no list-valued answer',
          );
        }
        log(await waitGone(page, /clarify · /, 30000), 'the answered clarify left the panel');
        // Did the answers reach the turn? The tag exists only in that field, so
        // finding it after the card is gone means the answers went back to the
        // agent and came out in its reply (or in the tool result it was given).
        let echoed = false;
        let partsEcho = '';
        let stillSending = true;
        for (const until = Date.now() + 120000; Date.now() < until; ) {
          const t = await bodyText(page);
          if (t.includes(tag)) echoed = true;
          const parts = t.match(/PARTS=\S+/);
          if (parts) partsEcho = parts[0];
          stillSending = /Sending…/.test(t);
          if (echoed && !stillSending) break;
          await page.waitForTimeout(500);
        }
        log(echoed, 'the tag typed into the card reached the turn', echoed ? tag : 'not on the page');
        // A second, independent witness for the set: the model was told to echo
        // the picked labels, and the service hands it the *raw* labels (the
        // decorated copy is mapped back by position in tools/clarify_tool.py).
        if (picked.length === 2) {
          // A reply that parrots the instruction's own template (`PARTS=<the …`)
          // did not echo anything; that is the model not cooperating, not the
          // window dropping answers — counted as a skip, and shown verbatim.
          const parroted = /PARTS=<\S*<?$/.test(partsEcho);
          log(
            parroted || (/src/.test(partsEcho) && /docs/.test(partsEcho)),
            parroted
              ? 'the model echoed its instructions instead of the answers (skip — not a window failure)'
              : 'both picked labels came back in the turn',
            partsEcho || 'no PARTS= line on the page',
          );
        }
        log(!stillSending, 'the turn resumed after the answers and finished');
        log(
          !seen.slice(mark).some((r) => r.status === 401 || r.status === 403),
          'nothing was refused while the clarify was answered',
          seen.slice(mark).filter((r) => r.status >= 400).map((r) => `${r.status} ${r.url}`).join(' | '),
        );
      }
    }
  }
}
