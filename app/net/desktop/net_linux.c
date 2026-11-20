#include "net.asuka.h"
#include "request.h"
#include <stdlib.h>

typedef struct { const char *base, *token, *agent, *id; asuka_call *call; } request;
static bool cancelled(void *call) { return asuka_call_cancelled(call); }
static void run(void *opaque) {
    request *q = opaque;
    roost_response r = q->id
        ? roost_transcript(q->base, q->token, q->agent, q->id, cancelled, q->call)
        : roost_sessions(q->base, q->token, cancelled, q->call);
    if (r.error) {
        asuka_error e = {0};
        if (cancelled(q->call)) asuka_error_cancelled(&e);
        else asuka_error_failed(&e, "roostnet", 0, "%s", r.error);
        asuka_call_fail(q->call, &e);
    } else if (q->id) net_Transport_transcript_done(q->call, (net_Response){r.status, r.body});
    else net_Transport_sessions_done(q->call, (net_Response){r.status, r.body});
    free(q);
}
static void read_hub(net_Transport *self, const char *base, const char *token, const char *agent, const char *id, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){base, token, agent, id, call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}
static void sessions(net_Transport *self, const char *base, const char *token, asuka_call *call) {
    read_hub(self, base, token, NULL, NULL, call);
}
static void transcript(net_Transport *self, const char *base, const char *token, const char *agent, const char *id, asuka_call *call) {
    read_hub(self, base, token, agent, id, call);
}
static const net_Transport_vtable vt = {.sessions = sessions, .transcript = transcript};
net_Transport *net_make_Transport(asuka_error *err) {
    net_Transport *t = malloc(sizeof *t);
    if (!t) { asuka_error_failed(err, "roostnet", 0, "unreachable"); return NULL; }
    t->vt = &vt;
    return t;
}
