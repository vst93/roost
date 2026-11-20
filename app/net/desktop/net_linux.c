#include "net.asuka.h"
#include "request.h"
#include <stdlib.h>

typedef struct { const char *base, *token; asuka_call *call; } request;
static bool cancelled(void *call) { return asuka_call_cancelled(call); }
static void run(void *opaque) {
    request *q = opaque;
    roost_response r = roost_sessions(q->base, q->token, cancelled, q->call);
    if (r.error) {
        asuka_error e = {0};
        if (cancelled(q->call)) asuka_error_cancelled(&e);
        else asuka_error_failed(&e, "roostnet", 0, "%s", r.error);
        asuka_call_fail(q->call, &e);
    } else net_Transport_sessions_done(q->call, (net_Response){r.status, r.body});
    free(q);
}
static void sessions(net_Transport *self, const char *base, const char *token, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){base, token, call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}
static const net_Transport_vtable vt = {.sessions = sessions};
net_Transport *net_make_Transport(asuka_error *err) {
    net_Transport *t = malloc(sizeof *t);
    if (!t) { asuka_error_failed(err, "roostnet", 0, "unreachable"); return NULL; }
    t->vt = &vt;
    return t;
}
