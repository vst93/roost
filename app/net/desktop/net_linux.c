#include "net.asuka.h"
#include "request.h"
#include <stdlib.h>

// One worker per call. A send waits for a whole turn (minutes), so it must not
// share a thread with a read — the reads would queue behind it and the window
// would look frozen while the answer is on its way.
typedef struct {
    const char *base, *token, *agent, *id, *text, *choice;
    // keys is the JSON array of key names the keystroke call carries, built by
    // the window from the runtime's closed set (app/terminal `keyBody`).
    const char *keys;
    long timeout_ms;
    long last_id, wait_ms;
    // lines bounds a screen read (0 = the hub's default); it travels to
    // roost_screen and is ignored by every other kind.
    long lines;
    // search_limit is the window the adapter's index is asked for (0 = the
    // hub's own default); only roost_search reads it.
    long search_limit;
    // cwd is where a new conversation starts; only roost_create reads it, and
    // NULL or "" means the runtime's own default.
    const char *cwd;
    int kind;
    asuka_call *call;
} request;

static bool cancelled(void *call) { return asuka_call_cancelled(call); }

static void run(void *opaque) {
    request *q = opaque;
    roost_response r;
    switch (q->kind) {
    case 2: r = roost_health(q->base, cancelled, q->call); break;
    case 1: r = roost_transcript(q->base, q->token, q->agent, q->id, cancelled, q->call); break;
    case 3: r = roost_send(q->base, q->token, q->agent, q->id, q->text, q->timeout_ms, cancelled, q->call); break;
    case 4: r = roost_agents(q->base, q->token, cancelled, q->call); break;
    case 5: r = roost_events(q->base, q->token, q->last_id, q->wait_ms, cancelled, q->call); break;
    case 6: r = roost_approvals(q->base, q->token, cancelled, q->call); break;
    case 7: r = roost_approve(q->base, q->token, q->id, q->choice, cancelled, q->call); break;
    case 8: r = roost_interrupt(q->base, q->token, q->id, cancelled, q->call); break;
    case 9: r = roost_clarify(q->base, q->token, q->id, q->text, cancelled, q->call); break;
    case 10: r = roost_value(q->base, q->token, q->id, q->text, cancelled, q->call); break;
    case 11: r = roost_screen(q->base, q->token, q->agent, q->id, q->lines, cancelled, q->call); break;
    case 12: r = roost_keys(q->base, q->token, q->agent, q->id, q->text, q->keys, cancelled, q->call); break;
    case 13: r = roost_search(q->base, q->token, q->agent, q->text, q->search_limit, cancelled, q->call); break;
    case 14: r = roost_create(q->base, q->token, q->agent, q->cwd, q->text, q->timeout_ms, cancelled, q->call); break;
    default: r = roost_sessions(q->base, q->token, cancelled, q->call); break;
    }
    if (r.error) {
        asuka_error e = {0};
        if (cancelled(q->call)) asuka_error_cancelled(&e);
        else asuka_error_failed(&e, "roostnet", 0, "%s", r.error);
        asuka_call_fail(q->call, &e);
    } else if (q->kind == 2) net_Transport_health_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 1) net_Transport_transcript_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 3) net_Transport_send_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 4) net_Transport_agents_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 5) net_Transport_events_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 6) net_Transport_approvals_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 7) net_Transport_approve_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 8) net_Transport_interrupt_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 9) net_Transport_clarify_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 10) net_Transport_value_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 11) net_Transport_screen_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 12) net_Transport_keys_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 13) net_Transport_search_done(q->call, (net_Response){r.status, r.body});
    else if (q->kind == 14) net_Transport_create_done(q->call, (net_Response){r.status, r.body});
    else net_Transport_sessions_done(q->call, (net_Response){r.status, r.body});
    free(q);
}

static void read_hub(net_Transport *self, const char *base, const char *token,
                     const char *agent, const char *id, const char *text,
                     long timeout_ms, int kind, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .agent = agent, .id = id, .text = text,
                       .timeout_ms = timeout_ms, .kind = kind, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

static void sessions(net_Transport *self, const char *base, const char *token, asuka_call *call) {
    read_hub(self, base, token, NULL, NULL, NULL, 0, 0, call);
}
static void transcript(net_Transport *self, const char *base, const char *token, const char *agent, const char *id, asuka_call *call) {
    read_hub(self, base, token, agent, id, NULL, 0, 1, call);
}
static void health(net_Transport *self, const char *base, asuka_call *call) {
    read_hub(self, base, NULL, NULL, NULL, NULL, 0, 2, call);
}
static void send(net_Transport *self, const char *base, const char *token,
                 const char *agent, const char *id, const char *text,
                 int64_t timeout_ms, asuka_call *call) {
    read_hub(self, base, token, agent, id, text, (long)timeout_ms, 3, call);
}

static void agents(net_Transport *self, const char *base, const char *token, asuka_call *call) {
    read_hub(self, base, token, NULL, NULL, NULL, 0, 4, call);
}

// events is the one call with two numbers of its own: where the last batch
// stopped, and how long this one may wait. They ride in the request struct
// rather than through read_hub's timeout_ms, which is the send's turn budget.
static void events(net_Transport *self, const char *base, const char *token,
                   int64_t last_id, int64_t wait_ms, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .last_id = (long)last_id,
                       .wait_ms = (long)wait_ms, .kind = 5, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

static void approvals(net_Transport *self, const char *base, const char *token, asuka_call *call) {
    read_hub(self, base, token, NULL, NULL, NULL, 0, 6, call);
}

// approve carries two strings of its own (the request id and the choice), so it
// fills the request struct rather than going through read_hub's send-shaped
// slots.
static void approve(net_Transport *self, const char *base, const char *token,
                    const char *id, const char *choice, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .id = id, .choice = choice,
                       .kind = 7, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

// interrupt carries one string of its own (the session id), like approve.
static void interrupt(net_Transport *self, const char *base, const char *token,
                      const char *id, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .id = id, .kind = 8, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

// clarify and value carry a body string where approve carries a label, so they
// fill the request struct directly rather than going through read_hub.
static void with_body(net_Transport *self, const char *base, const char *token,
                      const char *id, const char *text, int kind, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .id = id, .text = text,
                       .kind = kind, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

static void clarify(net_Transport *self, const char *base, const char *token,
                    const char *id, const char *answers, asuka_call *call) {
    with_body(self, base, token, id, answers, 9, call);
}

static void value(net_Transport *self, const char *base, const char *token,
                  const char *id, const char *text, asuka_call *call) {
    with_body(self, base, token, id, text, 10, call);
}

// screen is the terminal as a terminal: the one route that needs both halves of
// the address (the hub mounts an agent's surface under its name), so it fills
// the request by hand instead of going through one of the two shared helpers.
static void screen(net_Transport *self, const char *base, const char *token,
                   const char *agent, const char *id, int64_t lines, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .agent = agent, .id = id,
                       .lines = lines > 0 ? (long)lines : 0, .kind = 11, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

// keys is the terminal's write half. It needs both halves of the address like
// screen, plus a body (text and/or named keys) that request_linux.c validates
// before any request is made.
static void keys(net_Transport *self, const char *base, const char *token,
                 const char *agent, const char *id, const char *text,
                 const char *keys_json, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .agent = agent, .id = id,
                       .text = text, .keys = keys_json, .kind = 12, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

// search is a read with one string and one number of its own, so it fills the
// request struct rather than going through read_hub (whose timeout_ms slot is
// the send's turn budget).
static void search(net_Transport *self, const char *base, const char *token,
                   const char *agent, const char *query, int64_t limit, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .agent = agent, .text = query,
                       .search_limit = (long)limit, .kind = 13, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

// create starts a conversation on a channel: POST /api/v1/sessions with a cwd
// and the first message. It is the write whose target is a channel rather than a
// session, so it fills the request by hand (there is no id to pass).
static void create(net_Transport *self, const char *base, const char *token,
                   const char *agent, const char *cwd, const char *text,
                   int64_t timeout_ms, asuka_call *call) {
    (void)self;
    request *q = malloc(sizeof *q);
    if (q) {
        *q = (request){.base = base, .token = token, .agent = agent, .cwd = cwd,
                       .text = text, .timeout_ms = (long)timeout_ms,
                       .kind = 14, .call = call};
        if (asuka_desktop_spawn(run, q)) return;
        free(q);
    }
    asuka_error e = {0};
    asuka_error_failed(&e, "roostnet", 0, "unreachable");
    asuka_call_fail(call, &e);
}

static const net_Transport_vtable vt = {
    .sessions = sessions, .transcript = transcript, .health = health, .send = send,
    .agents = agents, .events_ = events, .approvals = approvals, .approve = approve,
    .interrupt = interrupt, .clarify = clarify, .value = value, .screen = screen,
    .keys = keys, .search = search, .create = create,
};
net_Transport *net_make_Transport(asuka_error *err) {
    net_Transport *t = malloc(sizeof *t);
    if (!t) { asuka_error_failed(err, "roostnet", 0, "unreachable"); return NULL; }
    t->vt = &vt;
    return t;
}
