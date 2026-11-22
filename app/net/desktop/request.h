#ifndef ROOST_REQUEST_H
#define ROOST_REQUEST_H
#include <stdbool.h>
#include <stdint.h>
// Result owns body. Errors are stable identifiers, never a URL or credential.
typedef struct { long status; char *body; const char *error; } roost_response;
roost_response roost_sessions(const char *base, const char *token,
                             bool (*cancelled)(void *), void *context);
roost_response roost_transcript(const char *base, const char *token,
                               const char *agent, const char *id,
                               bool (*cancelled)(void *), void *context);
// roost_health asks GET <base>/healthz with no credential at all: it is the one
// public endpoint, and the only way to tell "nothing listening" from "the token
// was refused" without spending a token.
roost_response roost_health(const char *base,
                            bool (*cancelled)(void *), void *context);
// roost_send runs one turn: POST <base>/api/v1/agents/{agent}/sessions/{id}/send
// with {"text": …} and ?timeout_ms=…, and waits for the whole turn. The HTTP
// budget is timeout_ms plus a grace period, so a turn that is still running is
// never reported as a network failure. Errors are the identifiers above plus
// invalid_text / invalid_timeout / invalid_target, and the request is not made
// for any of them.
roost_response roost_send(const char *base, const char *token,
                         const char *agent, const char *id, const char *text,
                         long timeout_ms,
                         bool (*cancelled)(void *), void *context);
// roost_create starts a conversation: POST <base>/api/v1/sessions with
// {"cwd": …, "text": …} and ?timeout_ms=…, and waits for the first turn. It is
// the route the CLI's own `send --new` uses (internal/hub handleCreateSession),
// and the one a channel that only types into an existing pane refuses with 501
// (the hub's `new` bit, M216-U15). `cwd` may be NULL or "" for the runtime's own
// default; it is left out of the body rather than sent as an empty string.
// `agent` names the channel: NULL or "" is the hub's primary, which is the bare
// route. Errors are the identifiers above plus invalid_text / invalid_timeout /
// invalid_target, and no request is made for any of them.
roost_response roost_create(const char *base, const char *token, const char *agent,
                            const char *cwd, const char *text, long timeout_ms,
                            bool (*cancelled)(void *), void *context);
// roost_agents asks GET <base>/api/v1/agents: the adapters this hub serves and
// what each can do. It is how a window knows whether a composer is honest.
roost_response roost_agents(const char *base, const char *token,
                           bool (*cancelled)(void *), void *context);
// roost_events reads GET <base>/api/v1/events for up to wait_ms and answers
// with the server-sent frames that arrived, verbatim. last_id > 0 is sent as
// Last-Event-ID, which is how a batch resumes where the previous one was cut.
// A deadline is how a batch ends, so CURLE_OPERATION_TIMEDOUT with a 200 head
// is a successful (if empty) answer, not an error. Redirects are refused like
// every other call: credentials do not travel to another host.
roost_response roost_events(const char *base, const char *token, long last_id,
                            long wait_ms,
                            bool (*cancelled)(void *), void *context);
// roost_approvals asks GET <base>/api/v1/approvals: what the agent is blocked
// on. It reads the hub's own pending map, so it goes nowhere near the service
// and an empty list is an answer, not a failure.
roost_response roost_approvals(const char *base, const char *token,
                              bool (*cancelled)(void *), void *context);
// roost_approve answers one pending request: POST
// <base>/api/v1/approvals/{id} {"choice": …}. The choice is checked against
// the four the protocol defines before any request is made (a fifth label is
// a client bug, and the hub would answer 400 for it).
roost_response roost_approve(const char *base, const char *token, const char *id,
                            const char *choice,
                            bool (*cancelled)(void *), void *context);
// roost_interrupt stops the turn a session is running: POST
// <base>/api/v1/sessions/{id}/interrupt. No body: this write does not carry
// text, it makes the agent stop. A 200 means the service accepted the stop, not
// that the turn is already over — the transcript is what says that.
roost_response roost_interrupt(const char *base, const char *token, const char *id,
                              bool (*cancelled)(void *), void *context);
// roost_clarify answers a clarify request: POST <base>/api/v1/approvals/{id}
// {"answers": {qid: text}}. `answers` must already be a JSON object; anything
// else is refused locally (invalid_answers) rather than sent as a body the hub
// will reject.
roost_response roost_clarify(const char *base, const char *token, const char *id,
                            const char *answers,
                            bool (*cancelled)(void *), void *context);
// roost_value answers a sudo/secret prompt: POST <base>/api/v1/approvals/{id}
// {"value": …}. The value is JSON-escaped here; an empty one is refused
// (invalid_text), because the service reads an empty value as "skip".
roost_response roost_value(const char *base, const char *token, const char *id,
                          const char *text,
                          bool (*cancelled)(void *), void *context);
// roost_screen asks GET <base>/api/v1/agents/{agent}/sessions/{id}/screen: the
// session's terminal as a terminal, which is a different document from the
// transcript (docs/POSITIONING.md §1, the experience axis' fourth item). `lines`
// of 0 asks for the hub's own default and is left out of the query. The body is
// the hub's own {text, lines?, how?, complete?, why?} and is forwarded verbatim:
// the provenance words are the runtime's, not this file's to rewrite.
//
// Read-only. Its write counterpart is roost_keys, and it is a keystroke path, not
// a second prompt: the pane is the user's live terminal, so both the workspace
// gate and the closed key-name set apply (docs/PRINCIPLES.md rule 6).
roost_response roost_screen(const char *base, const char *token, const char *agent,
                            const char *id, long lines,
                            bool (*cancelled)(void *), void *context);
// roost_keys types into the pane the screen read just showed: POST
// <base>/api/v1/agents/{agent}/sessions/{id}/keys with
// {"text": …, "keys": […]}, where `keys` is already a JSON array of key names
// (the window builds it from the closed set the runtime accepts, app/terminal
// `keyBody`). A body that is not one, and a call with neither text nor keys, are
// refused here as invalid_keys rather than sent as a request the hub will 400.
// The answer is the screen after the keys landed, so the view can replace what
// it shows without a second read.
//
// Nothing here takes over the user's terminal: this is one call, made because a
// person pressed a button in a view that exists to do exactly that (D0 rule 6).
roost_response roost_keys(const char *base, const char *token, const char *agent,
                         const char *id, const char *text, const char *keys,
                         bool (*cancelled)(void *), void *context);
// roost_search asks GET <base>/api/v1/search?q=…&limit=…: the adapter's own
// full-text index, read through the hub (internal/hub handleSearch, M22-S1 — the
// hub has had this route since then, and the window had no way to ask).
//
// `agent` names the channel to ask: "" is the hub's primary adapter (the bare
// route) and any other name is the mounted route under it (/api/v1/agents/{name}/
// search), because a search box that always asked the primary would answer a
// question about a channel the person is not looking at.
//
// `query` is trimmed and refused when empty (invalid_text) rather than sent: the
// hub answers 400 for one, and a window that sent it would be explaining a status
// it caused itself. It travels as an escaped URL parameter, so a space or an `&`
// in a search box cannot become a second parameter. `limit` of 0 asks the hub for
// its own default and is sent as 0 (the hub reads it that way); a negative one is
// clamped to 0 here.
roost_response roost_search(const char *base, const char *token, const char *agent,
                            const char *query, long limit,
                            bool (*cancelled)(void *), void *context);
#endif
