import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtemp, rm } from "node:fs/promises";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

import register from "./roost-context.js";

async function harness(t) {
  const requests = [];
  const server = createServer((socket) => {
    socket.on("data", (data) => {
      requests.push(JSON.parse(String(data)));
      socket.end("{}\n");
    });
  });
  const dir = await mkdtemp(join(tmpdir(), "roost-pi-"));
  const path = join(dir, "herdr.sock");
  await new Promise((resolve) => server.listen(path, resolve));
  const previous = { ...process.env };
  process.env.HERDR_ENV = "1";
  process.env.HERDR_SOCKET_PATH = path;
  process.env.HERDR_PANE_ID = "w1:p1";
  t.after(async () => {
    process.env = previous;
    server.close();
    await rm(dir, { recursive: true, force: true });
  });
  const handlers = {};
  register({ on: (name, fn) => { handlers[name] = fn; } });
  return { requests, handlers };
}

const context = {
  mode: "tui",
  model: { id: "gpt-5.4", provider: "openai-codex" },
  thinkingLevel: "xhigh",
  sessionManager: { getSessionFile: () => "/sessions/one.jsonl" },
  getContextUsage: () => ({ tokens: 42000, contextWindow: 100000 }),
};

test("reports the live reading and the session it belongs to", async (t) => {
  const { requests, handlers } = await harness(t);
  await handlers.session_start({}, context);
  assert.equal(requests.length, 1);
  const { params } = requests[0];
  assert.equal(params.pane_id, "w1:p1");
  assert.equal(params.agent, "pi");
  assert.equal(params.tokens.roost_pi_used, "42000");
  assert.equal(params.tokens.roost_pi_size, "100000");
  assert.equal(params.tokens.roost_pi_model, "gpt-5.4");
  assert.equal(params.tokens.roost_pi_provider, "openai-codex");
  assert.equal(params.tokens.roost_pi_effort, "xhigh");
  assert.equal(params.tokens.roost_pi_session,
    createHash("sha256").update("/sessions/one.jsonl").digest("hex"));
});

test("omits an unknown occupancy instead of inventing zero", async (t) => {
  const { requests, handlers } = await harness(t);
  const unknown = { ...context, getContextUsage: () => ({ tokens: null, contextWindow: 100000 }) };
  await handlers.turn_end({}, unknown);
  assert.equal(requests.at(-1).params.tokens.roost_pi_used, null);
  assert.equal(requests.at(-1).params.tokens.roost_pi_size, "100000");
});

test("clears every token when the session shuts down", async (t) => {
  const { requests, handlers } = await harness(t);
  await handlers.session_start({}, context);
  await handlers.session_shutdown({}, context);
  const cleared = requests.at(-1).params.tokens;
  assert.equal(cleared.roost_pi_session, null);
  assert.equal(cleared.roost_pi_used, null);
  assert.equal(cleared.roost_pi_model, null);
});

test("stays silent outside herdr and in headless modes", async (t) => {
  const { requests, handlers } = await harness(t);
  await handlers.session_start({}, { ...context, mode: "rpc" });
  assert.equal(requests.length, 0);
  const previous = process.env.HERDR_ENV;
  process.env.HERDR_ENV = "0";
  const handlers2 = {};
  register({ on: (name, fn) => { handlers2[name] = fn; } });
  process.env.HERDR_ENV = previous;
  assert.equal(handlers2.session_start, undefined);
});
