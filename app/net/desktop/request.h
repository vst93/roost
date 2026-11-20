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
#endif
