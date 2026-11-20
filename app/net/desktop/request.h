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
// roost_agents asks GET <base>/api/v1/agents: the adapters this hub serves and
// what each can do. It is how a window knows whether a composer is honest.
roost_response roost_agents(const char *base, const char *token,
                           bool (*cancelled)(void *), void *context);
#endif
