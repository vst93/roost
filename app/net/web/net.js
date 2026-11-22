// The net package on the web: the same eleven calls, over fetch, with the same
// refusals the desktop's C makes before a request is ever sent.
//
// The rules are not re-invented here — they are the ones app/net/desktop/
// request_linux.c enforces, and the window depends on them:
//
//  * a base URL is https anywhere, or http only on 127.0.0.1 / [::1]: a token
//    that travels in a header must not travel in the clear to another host;
//  * no userinfo, no query, no fragment in the base (they would be joined with
//    the route, and a `?` in a base silently moves the route into a value);
//  * redirects are refused, never followed (credentials do not change host);
//  * a token is printable ASCII and bounded, because a newline in a header is
//    a request-splitting bug, not a token;
//  * errors are the stable words the window already maps to sentences:
//    invalid_url / invalid_token / invalid_target / invalid_text /
//    invalid_timeout / invalid_choice / invalid_answers / too_large /
//    unreachable / timeout / cancelled. A sentence invented here would be a
//    sentence the catalog cannot translate.
//
// Two things cannot be the desktop's: `fetch` cannot read a 3xx it refused
// (a cross-origin redirect answers as an opaque one), so a refused redirect is
// reported as 302 with an empty body — the app's own `tr.redirect()` sentence —
// and the browser's CORS answer is reported as "unreachable", which is what it
// is from the page's side.

const BODY_LIMIT = 4 * 1024 * 1024;
const TEXT_LIMIT = 1024 * 1024;
const SEND_GRACE_MS = 15000;
const SEND_TIMEOUT_MAX_MS = 3600000;
const EVENT_MIN_MS = 500;
const EVENT_WAIT_MIN_MS = 500;
const EVENT_WAIT_MAX_MS = 60000;

// fail is one refusal, as the window reads it.
//
// `e.message` is the whole contract: app/app.asuka compares it to "invalid_url",
// "invalid_token", "unreachable" and so on. A plain `new Error("invalid_url")`
// arrives with the domain "Error", and the core's status decoder then makes the
// message `invalid_url (Error 0)` — every specific refusal silently degrades to
// the generic "hub unreachable" sentence (measured in the R10 probe). An empty
// name is how a JavaScript error arrives with a message and nothing else.
function fail(word) {
  const e = new Error(word);
  e.name = "";
  return e;
}

function segmentOk(part) {
  if (!part || part.length > 2048) return false;
  if (part === "." || part === "..") return false;
  for (const ch of part) {
    const c = ch.codePointAt(0);
    if (c < 32 || c === 127 || ch === "/" || ch === "\\") return false;
  }
  return true;
}

function tokenOk(token) {
  if (!token || token.length > 8192) return false;
  for (let i = 0; i < token.length; i++) {
    const c = token.charCodeAt(i);
    if (c <= 32 || c >= 127) return false;
  }
  return true;
}

// base parses the connection into what a route is joined to, or throws the
// identifier the window knows.
function base(raw) {
  if (!raw || raw.length > 8192) throw fail("invalid_url");
  let url;
  try { url = new URL(raw) } catch { throw fail("invalid_url") }
  if (url.username || url.password || url.search || url.hash) throw fail("invalid_url");
  const local = url.hostname === "127.0.0.1" || url.hostname === "[::1]" || url.hostname === "::1";
  if (url.protocol !== "https:" && !(url.protocol === "http:" && local)) throw fail("invalid_url");
  let path = url.pathname;
  while (path.length && path.endsWith("/")) path = path.slice(0, -1);
  return url.origin + path;
}

function target(agent, id) {
  if (!segmentOk(agent) || !segmentOk(id)) throw fail("invalid_target");
  return { agent: encodeURIComponent(agent), id: encodeURIComponent(id) };
}

function choiceOk(choice) {
  return choice === "once" || choice === "session" || choice === "always" || choice === "deny";
}

function answersOk(answers) {
  if (!answers || answers.length < 3 || answers.length > TEXT_LIMIT) return false;
  return answers.startsWith("{") && answers.endsWith("}");
}

// keysOk is the shape of a keystroke body's key list: a JSON array of short
// names, the same rule the desktop transport applies (roostnet request_linux.c)
// and the same set the runtime accepts (internal/agent/herdr namedKeys). An
// unquoted name or an escape sequence is a client bug, and sending it would be
// a body the hub refuses with a 400 this window then has to explain.
function keysOk(keys) {
  if (typeof keys !== "string" || keys.length < 2 || keys.length > 256) return false;
  if (!keys.startsWith("[") || !keys.endsWith("]")) return false;
  for (let i = 1; i + 1 < keys.length; i++) {
    const c = keys[i];
    if (c === '"' || c === "," || c === " ") continue;
    if (c >= "a" && c <= "z") continue;
    if (c >= "0" && c <= "9") continue;
    if (c === "+" || c === "-" || c === "_") continue;
    return false;
  }
  return true;
}

// request is one call: a timeout, the caller's cancellation, and the answer's
// status and text. A redirect is reported as 302 (see the note at the top); a
// network failure or a CORS refusal is "unreachable"; the deadline is "timeout".
async function request(signal, method, url, token, body, timeoutMS) {
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort() }, timeoutMS);
  const onAbort = () => controller.abort();
  if (signal) signal.addEventListener("abort", onAbort);
  const headers = {};
  if (token) headers["Authorization"] = "Bearer " + token;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  let response;
  try {
    response = await fetch(url, {
      method,
      headers,
      body,
      redirect: "manual",
      cache: "no-store",
      signal: controller.signal,
    });
  } catch (e) {
    if (timedOut) throw fail("timeout");
    if (signal && signal.aborted) throw fail("cancelled");
    throw fail("unreachable");
  } finally {
    clearTimeout(timer);
    if (signal) signal.removeEventListener("abort", onAbort);
  }
  if (response.type === "opaqueredirect") return { status: 302, body: "" };
  const text = await response.text().catch(() => "");
  if (text.length > BODY_LIMIT) throw fail("too_large");
  return { status: response.status, body: text };
}

function sessions(signal, raw, token) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  return request(signal, "GET", base_ + "/api/v1/sessions?limit=0", token, undefined, 10000);
}

function transcript(signal, raw, token, agent, id) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  const t = target(agent, id);
  return request(signal, "GET",
    base_ + "/api/v1/agents/" + t.agent + "/sessions/" + t.id + "/transcript?limit=0&expand=1",
    token, undefined, 10000);
}

function health(signal, raw) {
  const base_ = base(raw);
  return request(signal, "GET", base_ + "/healthz", "", undefined, 10000);
}

function send(signal, raw, token, agent, id, text, timeoutMS) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  const t = target(agent, id);
  if (!text || text.length > TEXT_LIMIT) throw fail("invalid_text");
  if (!(timeoutMS > 0) || timeoutMS > SEND_TIMEOUT_MAX_MS) throw fail("invalid_timeout");
  return request(signal, "POST",
    base_ + "/api/v1/agents/" + t.agent + "/sessions/" + t.id + "/send?timeout_ms=" + timeoutMS,
    token, JSON.stringify({ text }), timeoutMS + SEND_GRACE_MS);
}

// create starts a conversation: POST /api/v1/sessions with the first message and
// an optional cwd. `agent` names the channel ("" is the hub's primary, the bare
// route), and `cwd` "" means the runtime's own default — the key is left out
// rather than sent empty, so the hub's own "no cwd" reading is the only one.
// A channel that cannot start one answers 501 (the hub's `new` bit), which the
// window reads before drawing the control (app/send `newableFrom`).
function create(signal, raw, token, agent, cwd, text, timeoutMS) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!text || text.length > TEXT_LIMIT) throw fail("invalid_text");
  if (!(timeoutMS > 0) || timeoutMS > SEND_TIMEOUT_MAX_MS) throw fail("invalid_timeout");
  let route = base_ + "/api/v1/sessions";
  if (agent) {
    if (!segmentOk(agent)) throw fail("invalid_target");
    route = base_ + "/api/v1/agents/" + encodeURIComponent(agent) + "/sessions";
  }
  const body = { text };
  if (cwd) {
    if (typeof cwd !== "string" || cwd.length > TEXT_LIMIT) throw fail("invalid_target");
    body.cwd = cwd;
  }
  return request(signal, "POST", route + "?timeout_ms=" + timeoutMS,
    token, JSON.stringify(body), timeoutMS + SEND_GRACE_MS);
}

function agents(signal, raw, token) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  return request(signal, "GET", base_ + "/api/v1/agents", token, undefined, 10000);
}

// events reads one batch of the hub's feed. A batch ends at its deadline, at a
// frame boundary once the minimum window has passed, or at a connection that
// dropped — and what arrived is the answer in all three cases (app/live.asuka
// resumes from the last id it got, and never delivers a frame twice).
async function events(signal, raw, token, lastID, waitMS) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  const wait = Math.min(Math.max(waitMS, EVENT_WAIT_MIN_MS), EVENT_WAIT_MAX_MS);
  const controller = new AbortController();
  const onAbort = () => controller.abort();
  if (signal) signal.addEventListener("abort", onAbort);
  const timer = setTimeout(() => controller.abort(), wait);
  const headers = { Authorization: "Bearer " + token, Accept: "text/event-stream", "Cache-Control": "no-cache" };
  if (lastID > 0) headers["Last-Event-ID"] = String(lastID);
  const started = Date.now();
  let status = 0;
  let text = "";
  try {
    const response = await fetch(base_ + "/api/v1/events", {
      method: "GET", headers, redirect: "manual", cache: "no-store", signal: controller.signal,
    });
    if (response.type === "opaqueredirect") return { status: 302, body: "" };
    status = response.status;
    if (status !== 200) return { status, body: "" };
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      text += decoder.decode(value, { stream: true });
      if (text.length > BODY_LIMIT) throw fail("too_large");
      // The desktop's own rule: a batch may end early only at a frame boundary
      // that follows a `data:` line, and only once the minimum window passed —
      // the hub's preamble ends with a blank line too, and ending there throws
      // away the replay one write behind it.
      if (text.length > 3 && text.endsWith("\n\n") && text.includes("data:") &&
          Date.now() - started >= EVENT_MIN_MS) break;
    }
    text += decoder.decode();
    return { status, body: text };
  } catch (e) {
    if (signal && signal.aborted) throw fail("cancelled");
    // The deadline (or the reader's own abort) is how a batch ends, and a batch
    // that saw nothing is an empty one, not a failure. A connection that died
    // mid-stream keeps what arrived for the same reason.
    if (status === 200) return { status, body: text };
    if (e instanceof Error && e.message === "too_large") throw e;
    throw fail("unreachable");
  } finally {
    clearTimeout(timer);
    if (signal) signal.removeEventListener("abort", onAbort);
    controller.abort();
  }
}

function approvals(signal, raw, token) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  return request(signal, "GET", base_ + "/api/v1/approvals", token, undefined, 10000);
}

function approve(signal, raw, token, id, choice) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(id)) throw fail("invalid_target");
  if (!choiceOk(choice)) throw fail("invalid_choice");
  return request(signal, "POST", base_ + "/api/v1/approvals/" + encodeURIComponent(id),
    token, JSON.stringify({ choice }), 10000);
}

function interrupt(signal, raw, token, id) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(id)) throw fail("invalid_target");
  return request(signal, "POST", base_ + "/api/v1/sessions/" + encodeURIComponent(id) + "/interrupt",
    token, "", 10000);
}

function clarify(signal, raw, token, id, answers) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(id)) throw fail("invalid_target");
  if (!answersOk(answers)) throw fail("invalid_answers");
  return request(signal, "POST", base_ + "/api/v1/approvals/" + encodeURIComponent(id),
    token, '{"answers":' + answers + "}", 10000);
}

function value(signal, raw, token, id, text) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(id)) throw fail("invalid_target");
  if (!text || text.length > TEXT_LIMIT) throw fail("invalid_text");
  return request(signal, "POST", base_ + "/api/v1/approvals/" + encodeURIComponent(id),
    token, JSON.stringify({ value: text }), 10000);
}

// screen reads a session's terminal as a terminal (GET
// /api/v1/sessions/{id}/screen). It is the one route whose `agent` half is
// mandatory: the hub mounts an agent's surface under its name, and a screen
// with no agent would be a guess about which runtime's pane was meant. `lines`
// of 0 asks for the hub's default, so the query is omitted rather than sent as
// a zero the hub would have to interpret.
// search reads the adapter's own index (GET /api/v1/search). It is a GET with
// the query in the URL, so the query is encoded as a parameter — a `&` or a `#`
// typed into a search box must not become structure. An empty query is refused
// here (invalid_text) rather than sent, for the same reason the desktop's C
// refuses it: the hub answers 400 for one.
function search(signal, raw, token, agent, query, limit) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  const q = (query || "").trim();
  if (!q || q.length > TEXT_LIMIT) throw fail("invalid_text");
  // "" is the hub's primary adapter (the bare route); a name is its mounted one.
  let route = base_ + "/api/v1/search";
  if (agent) {
    if (!segmentOk(agent)) throw fail("invalid_target");
    route = base_ + "/api/v1/agents/" + encodeURIComponent(agent) + "/search";
  }
  const n = limit > 0 ? limit : 0;
  return request(signal, "GET",
    route + "?q=" + encodeURIComponent(q) + "&limit=" + encodeURIComponent(String(n)),
    token, undefined, 10000);
}

function screen(signal, raw, token, agent, id, lines) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(agent)) throw fail("invalid_target");
  if (!segmentOk(id)) throw fail("invalid_target");
  const query = lines > 0 ? "?lines=" + encodeURIComponent(String(lines)) : "";
  return request(signal, "GET",
    base_ + "/api/v1/agents/" + encodeURIComponent(agent) + "/sessions/" + encodeURIComponent(id) + "/screen" + query,
    token, undefined, 10000);
}

function keys(signal, raw, token, agent, id, text, keys_json) {
  const base_ = base(raw);
  if (!tokenOk(token)) throw fail("invalid_token");
  if (!segmentOk(agent)) throw fail("invalid_target");
  if (!segmentOk(id)) throw fail("invalid_target");
  if (!keysOk(keys_json)) throw fail("invalid_keys");
  if (typeof text !== "string" || text.length > TEXT_LIMIT) throw fail("invalid_keys");
  if (!text && keys_json === "[]") throw fail("invalid_keys");
  return request(signal, "POST",
    base_ + "/api/v1/agents/" + encodeURIComponent(agent) + "/sessions/" + encodeURIComponent(id) + "/keys",
    token, JSON.stringify({ text, keys: JSON.parse(keys_json) }), 10000);
}

export function makeTransport() {
  return {
    sessions, transcript, health, send, agents, events, approvals, approve, interrupt, clarify, value, screen, keys, search, create,
  };
}
