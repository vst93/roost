#include "request.h"
#include <curl/curl.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define BODY_LIMIT (4 * 1024 * 1024)
// A prompt is a message, not a file: 1 MiB is already far past anything a
// person types, and it bounds the escaped body this file allocates.
#define TEXT_LIMIT (1024 * 1024)
// A send waits for a whole turn. The budget is the hub's own timeout_ms plus
// the time the answer takes to travel: anything shorter reports "network" for
// a turn that is still running, which is the lie M163-A7 measured (a 83 s turn
// against a 60 s default).
#define SEND_GRACE_MS 15000L
#define SEND_TIMEOUT_MAX_MS 3600000L
// EVENT_MIN_MS is the shortest batch: below it a batch is not worth a
// connection, above it the window is behind a model that writes quickly.
// 500 ms is the shortest batch: a live turn costs at most two connections a
// second (the hub keeps its upstream subscription alive between them), and the
// window is at most half a second behind the text it is showing.
#define EVENT_MIN_MS 500L
// EVENT_IDLE_MS ends a batch that carried nothing but heartbeats.
#define EVENT_IDLE_MS 2000L

static pthread_once_t curl_once = PTHREAD_ONCE_INIT;
static void init_curl(void) { curl_global_init(CURL_GLOBAL_DEFAULT); }
typedef struct {
    char *data; size_t size; bool oversized;
    // events marks a feed batch: it ends at a frame boundary once the minimum
    // window has passed (EVENT_MIN_MS), instead of waiting out the deadline.
    // Without that, a turn that writes its answer in one second would still
    // reach the window a batch later, and "live" would mean "one redraw".
    bool events, done;
    long started;
    // status is the head's code, read as it arrives. An events batch ends at
    // its deadline, and curl reports that as an error even though the hub
    // answered 200 long before: without the status the caller cannot tell an
    // empty stream from a refused one.
    long status;
    bool (*cancelled)(void *); void *context;
} transfer;
static long now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec * 1000L + ts.tv_nsec / 1000000L;
}
static size_t receive(char *data, size_t size, size_t count, void *opaque) {
    transfer *t = opaque;
    if (count && size > (BODY_LIMIT - t->size) / count) { t->oversized = true; return 0; }
    size_t n = size * count;
    char *p = realloc(t->data, t->size + n + 1);
    if (!p) return 0;
    t->data = p;
    memcpy(p + t->size, data, n);
    t->size += n;
    p[t->size] = 0;
    // A batch ends at a frame boundary, never inside one: the caller parses
    // whole frames and resumes after the last id it got. It also only ends on a
    // boundary that follows a `data:` line — the hub's preamble (comment,
    // retry, ping) ends with a blank line too, and ending there throws away the
    // replay that is one write behind it (measured: every batch answered with
    // the 41-byte preamble while a resume was pending, because the connection
    // setup took longer than the minimum window).
    if (t->events && t->size > 3 && !memcmp(p + t->size - 2, "\n\n", 2) &&
        memmem(p, t->size, "data:", 5) && now_ms() - t->started >= EVENT_MIN_MS &&
        // Two batches in a row that saw nothing means the deadline, not the
        // boundary, is doing the work: the hub's heartbeat is one write every
        // 15 s, so waiting for a `data:` line costs a connection that stays
        // open doing nothing. A connection that carries only pings ends at its
        // deadline; the caller comes straight back and resumes.
        (t->size > 64 || now_ms() - t->started >= EVENT_IDLE_MS)) {
        t->done = true;
        return 0; // aborts the transfer; what arrived is the answer
    }
    return n;
}
// head reads the response's status line. Only the last one counts: a 1xx
// interim answer is not the answer.
static size_t head(char *data, size_t size, size_t count, void *opaque) {
    transfer *t = opaque;
    size_t n = size * count;
    if (n > 9 && !strncmp(data, "HTTP/", 5)) {
        char *sp = memchr(data, ' ', n);
        if (sp) t->status = strtol(sp + 1, NULL, 10);
    }
    return n;
}
static int progress(void *opaque, curl_off_t a, curl_off_t b, curl_off_t c, curl_off_t d) {
    (void)a; (void)b; (void)c; (void)d;
    transfer *t = opaque;
    return t->cancelled && t->cancelled(t->context);
}
static bool has_part(CURLU *url, CURLUPart part) {
    char *s = NULL;
    bool found = curl_url_get(url, part, &s, 0) == CURLUE_OK;
    curl_free(s);
    return found;
}

// A path segment that may be put in a route: the hub rejects the same shapes
// (internal/hub splitPath), so a client that sends one would only learn about
// it from a 400. Rejecting here keeps the error stable and keeps the request
// from being made at all.
static bool segment_ok(const char *part) {
    if (!part || !*part || strlen(part) > 2048) return false;
    if (!strcmp(part, ".") || !strcmp(part, "..")) return false;
    for (const unsigned char *c = (const unsigned char *)part; *c; c++)
        if (*c < 32 || *c == 127 || *c == '/' || *c == '\\') return false;
    return true;
}

// json_escape quotes a prompt for a JSON body. Control characters become \u00XX
// so a prompt with a tab or a stray 0x1b cannot break the body, and everything
// else (including UTF-8, which needs no escaping) is copied through.
static char *json_escape(const char *s) {
    size_t n = strlen(s);
    char *out = malloc(n * 6 + 1);
    if (!out) return NULL;
    char *p = out;
    for (const unsigned char *c = (const unsigned char *)s; *c; c++) {
        switch (*c) {
        case '"': *p++ = '\\'; *p++ = '"'; break;
        case '\\': *p++ = '\\'; *p++ = '\\'; break;
        case '\n': *p++ = '\\'; *p++ = 'n'; break;
        case '\r': *p++ = '\\'; *p++ = 'r'; break;
        case '\t': *p++ = '\\'; *p++ = 't'; break;
        default:
            if (*c < 0x20) p += sprintf(p, "\\u%04x", *c);
            else *p++ = (char)*c;
        }
    }
    *p = 0;
    return out;
}

enum {
    KIND_SESSIONS = 0, KIND_TRANSCRIPT = 1, KIND_HEALTH = 2, KIND_SEND = 3,
    KIND_AGENTS = 4, KIND_EVENTS = 5, KIND_APPROVALS = 6, KIND_APPROVE = 7,
    KIND_INTERRUPT = 8, KIND_CLARIFY = 9, KIND_VALUE = 10, KIND_SCREEN = 11,
    KIND_KEYS = 12, KIND_SEARCH = 13, KIND_CREATE = 14,
};

// SEARCH_TEXT_LIMIT bounds a query string. The hub answers 400 for a `q` that is
// empty after trimming, and a query is a few words: 4 KiB is already a paragraph
// nobody types into a search field, and it bounds the escaped URL this file
// allocates.
#define SEARCH_TEXT_LIMIT 4096L

// EVENT_WAIT_MAX_MS bounds one events connection. A batch is a connection, so
// the wait is also how long a stop takes to be noticed: seconds, not minutes.
#define EVENT_WAIT_MIN_MS 500L
#define EVENT_WAIT_MAX_MS 60000L

// choice_ok is the protocol's own answer set (internal/agent Approver: once /
// session / always / deny). A label outside it is a client bug: the hub would
// answer 400 for it, and this window would then have to explain a status it
// caused itself.
static bool choice_ok(const char *choice) {
    if (!choice) return false;
    return !strcmp(choice, "once") || !strcmp(choice, "session") ||
           !strcmp(choice, "always") || !strcmp(choice, "deny");
}

// answers_ok is the shape of a clarify body's payload: a JSON object and
// nothing else. The window builds it (app/approve `answerBody`), and a caller
// that hands this a list, a string or an empty body is a client bug the hub
// would answer 400 for.
static bool answers_ok(const char *answers) {
    if (!answers) return false;
    size_t n = strlen(answers);
    if (n < 3 || n > TEXT_LIMIT) return false;
    if (answers[0] != '{' || answers[n - 1] != '}') return false;
    return true;
}

// keys_ok is the shape of a keystroke body's key list: a JSON array of short
// names ([a-z0-9+_-]) and nothing else. The window builds it from the set the
// runtime accepts (internal/agent/herdr's namedKeys), so a caller that hands
// this an object, a bare word or a raw escape sequence is a client bug — and an
// unquoted name would go out as a body the hub cannot read.
static bool keys_ok(const char *keys) {
    if (!keys) return false;
    size_t n = strlen(keys);
    if (n < 2 || n > 256) return false;
    if (keys[0] != '[' || keys[n - 1] != ']') return false;
    for (size_t i = 1; i + 1 < n; i++) {
        char c = keys[i];
        if (c == '"' || c == ',' || c == ' ') continue;
        if ((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) continue;
        if (c == '+' || c == '-' || c == '_') continue;
        return false;
    }
    return true;
}

typedef struct {
    const char *base, *token, *agent, *id, *text, *choice;
    // keys is a JSON array of key names, already built and validated by the
    // caller's own set (app/terminal `keyBody`); only roost_keys reads it.
    const char *keys;
    int kind;
    long timeout_ms;
    long last_id, wait_ms;
    // lines bounds a screen read; 0 asks the hub for its own default and is
    // left out of the query rather than sent as a zero the hub would have to
    // interpret (the hub reads lines<=0 as "the adapter's default").
    long lines;
    // search_limit is the window the adapter's index is asked for (0 = the
    // hub's own default, internal/hub defaultSearchLimit). It rides here rather
    // than through timeout_ms, which is the send's turn budget.
    long search_limit;
    // cwd is where a *new* conversation should start (only KIND_CREATE reads
    // it). NULL and "" both mean the runtime's own default, which is left out of
    // the body rather than sent as an empty string the hub would have to
    // interpret (internal/hub handleCreateSession takes "" as "no cwd").
    const char *cwd;
} call_args;

static roost_response exchange(const call_args *q,
                             bool (*cancelled)(void *), void *context) {
    pthread_once(&curl_once, init_curl);
    roost_response result = {0};
    CURLU *url = curl_url();
    char *scheme = NULL, *host = NULL, *path = NULL, *full = NULL;
    char *escaped_agent = NULL, *escaped_id = NULL, *payload = NULL, *quoted = NULL;
    CURL *curl = NULL;
    struct curl_slist *headers = NULL;
    transfer t = {.cancelled = cancelled, .context = context,
                  .events = q->kind == KIND_EVENTS, .started = now_ms()};
    result.error = "invalid_url";
    if (!url || strlen(q->base) > 8192 || curl_url_set(url, CURLUPART_URL, q->base, 0)) goto done;
    if (has_part(url, CURLUPART_USER) || has_part(url, CURLUPART_PASSWORD) ||
        has_part(url, CURLUPART_QUERY) || has_part(url, CURLUPART_FRAGMENT)) goto done;
    if (curl_url_get(url, CURLUPART_SCHEME, &scheme, 0) ||
        curl_url_get(url, CURLUPART_HOST, &host, 0) ||
        curl_url_get(url, CURLUPART_PATH, &path, 0)) goto done;
    bool local = !strcmp(host, "127.0.0.1") || !strcmp(host, "[::1]");
    if (strcmp(scheme, "https") && (strcmp(scheme, "http") || !local)) goto done;
    size_t n = strlen(path);
    while (n && path[n - 1] == '/') n--;
    char endpoint[22000];
    // Big enough for a search query at its limit: every byte of it may become
    // three (`%20`), plus the `q=` and `limit=` around it. The other routes use
    // a few dozen bytes of it.
    char query[SEARCH_TEXT_LIMIT * 3 + 64] = "";
    if (n > 8192) goto done;
    if (q->kind == KIND_HEALTH) {
        // The public liveness probe: /healthz, no credential.
        snprintf(endpoint, sizeof endpoint, "%.*s/healthz", (int)n, path);
    } else if (q->kind == KIND_SESSIONS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/sessions", (int)n, path);
        snprintf(query, sizeof query, "limit=0");
    } else if (q->kind == KIND_AGENTS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents", (int)n, path);
    } else if (q->kind == KIND_EVENTS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/events", (int)n, path);
    } else if (q->kind == KIND_APPROVALS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/approvals", (int)n, path);
    } else if (q->kind == KIND_SEARCH) {
        // The agent's own index, read through the hub. The query is a person's
        // words, so it is escaped as a URL parameter rather than pasted into a
        // route: a `&` or a space in a search box must not become a second
        // parameter or a malformed request.
        //
        // An empty query is refused here (invalid_text), not sent: the hub
        // answers 400 for one, and a window that sent it would be explaining a
        // status it caused itself.
        // A named channel is the hub's mounted route (/api/v1/agents/{name}/
        // search, internal/hub's path rewrite); "" is the primary, whose route
        // is the bare one.
        if (q->agent && *q->agent) {
            result.error = "invalid_target";
            if (!segment_ok(q->agent)) goto done;
            escaped_agent = curl_easy_escape(NULL, q->agent, 0);
            if (!escaped_agent) goto done;
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents/%s/search",
                     (int)n, path, escaped_agent);
        } else {
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/search", (int)n, path);
        }
        result.error = "invalid_text";
        if (!q->text) goto done;
        // Trim: " " is empty to the hub (it trims before the 400), so a request
        // that can only fail is not worth making.
        const char *first = q->text;
        while (*first == ' ' || *first == '\t' || *first == '\n' || *first == '\r') first++;
        size_t qlen = strlen(first);
        while (qlen && (first[qlen - 1] == ' ' || first[qlen - 1] == '\t' ||
                        first[qlen - 1] == '\n' || first[qlen - 1] == '\r')) qlen--;
        if (!qlen || qlen > SEARCH_TEXT_LIMIT) goto done;
        char *escaped_q = curl_easy_escape(NULL, first, (int)qlen);
        if (!escaped_q) goto done;
        // limit is always sent: the window's own default is what the hub would
        // default to anyway, and sending it keeps 0 ("the adapter's default")
        // meaning the same thing on both sides.
        snprintf(query, sizeof query, "q=%s&limit=%ld", escaped_q,
                 q->search_limit > 0 ? q->search_limit : 0L);
        curl_free(escaped_q);
    } else if (q->kind == KIND_SCREEN) {
        // The terminal as a terminal. Both halves of the route are mandatory:
        // the hub mounts an agent's surface under its name, and a screen with
        // no agent would be a guess about which runtime's pane was meant.
        result.error = "invalid_target";
        if (!segment_ok(q->agent) || !segment_ok(q->id)) goto done;
        escaped_agent = curl_easy_escape(NULL, q->agent, 0);
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_agent || !escaped_id) goto done;
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents/%s/sessions/%s/screen",
                 (int)n, path, escaped_agent, escaped_id);
        if (q->lines > 0) snprintf(query, sizeof query, "lines=%ld", q->lines);
    } else if (q->kind == KIND_KEYS) {
        // The write half of the terminal view: text and/or named keys, into the
        // pane the screen read just showed. Both halves of the route are
        // mandatory for the same reason /screen's are — a keystroke with no
        // agent would be a guess about which runtime's pane was meant.
        result.error = "invalid_target";
        if (!segment_ok(q->agent) || !segment_ok(q->id)) goto done;
        escaped_agent = curl_easy_escape(NULL, q->agent, 0);
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_agent || !escaped_id) goto done;
        snprintf(endpoint, sizeof endpoint,
                 "%.*s/api/v1/agents/%s/sessions/%s/keys",
                 (int)n, path, escaped_agent, escaped_id);
        result.error = "invalid_keys";
        if (!keys_ok(q->keys)) goto done;
        if (!q->text || strlen(q->text) > TEXT_LIMIT) goto done;
        // A call with neither half is not a keystroke: the hub answers 400 for
        // it, and a button that sends an empty call is a button that looks like
        // it typed something when it did not.
        if (!*q->text && !strcmp(q->keys, "[]")) goto done;
        quoted = json_escape(q->text);
        if (!quoted) goto done;
        size_t need = strlen(quoted) + strlen(q->keys) + 32;
        payload = malloc(need);
        if (!payload) goto done;
        snprintf(payload, need, "{\"text\":\"%s\",\"keys\":%s}", quoted, q->keys);
    } else if (q->kind == KIND_INTERRUPT) {
        // The stop is a write with no body. The hub's route is the session's
        // own, so the id is segment-checked like every other id.
        result.error = "invalid_target";
        if (!segment_ok(q->id)) goto done;
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_id) goto done;
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/sessions/%s/interrupt", (int)n, path, escaped_id);
        // POST with an empty body: curl only sets POST when it has a payload,
        // and the hub's route rejects a GET with 405.
        payload = malloc(1);
        if (!payload) goto done;
        payload[0] = 0;
    } else if (q->kind == KIND_CLARIFY || q->kind == KIND_VALUE) {
        // Both answer the same route; what differs is the body's key. The id is
        // segment-checked and escaped like every other id.
        result.error = "invalid_target";
        if (!segment_ok(q->id)) goto done;
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_id) goto done;
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/approvals/%s", (int)n, path, escaped_id);
        if (q->kind == KIND_CLARIFY) {
            result.error = "invalid_answers";
            if (!answers_ok(q->text)) goto done;
            size_t need = strlen(q->text) + 14;
            payload = malloc(need);
            if (!payload) goto done;
            snprintf(payload, need, "{\"answers\":%s}", q->text);
        } else {
            // An empty value already means "skip" on the wire (internal/hub
            // handleApprovalAnswer), so a caller sending one is answering
            // nothing: refuse it here instead of sending a skip.
            result.error = "invalid_text";
            if (!q->text || !*q->text || strlen(q->text) > TEXT_LIMIT) goto done;
            char *quoted = json_escape(q->text);
            if (!quoted) goto done;
            size_t need = strlen(quoted) + 16;
            payload = malloc(need);
            if (!payload) { free(quoted); goto done; }
            snprintf(payload, need, "{\"value\":\"%s\"}", quoted);
            free(quoted);
        }
    } else if (q->kind == KIND_APPROVE) {
        // The request id goes in the route, so it is escaped and segment-checked
        // like any other id: an id that would escape its segment is refused
        // before a request is made, not after the hub answers 400.
        result.error = "invalid_target";
        if (!segment_ok(q->id)) goto done;
        if (!choice_ok(q->choice)) {
            result.error = "invalid_choice";
            goto done;
        }
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_id) goto done;
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/approvals/%s", (int)n, path, escaped_id);
        size_t need = strlen(q->choice) + 16;
        payload = malloc(need);
        if (!payload) goto done;
        snprintf(payload, need, "{\"choice\":\"%s\"}", q->choice);
    } else if (q->kind == KIND_CREATE) {
        // A new conversation. The channel is optional (`agent` "" is the hub's
        // primary, the bare route), so the id half of the address does not exist
        // here — this is the one write whose target is a channel, not a session.
        if (q->agent && *q->agent) {
            result.error = "invalid_target";
            if (!segment_ok(q->agent)) goto done;
            escaped_agent = curl_easy_escape(NULL, q->agent, 0);
            if (!escaped_agent) goto done;
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents/%s/sessions",
                     (int)n, path, escaped_agent);
        } else {
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/sessions", (int)n, path);
        }
        if (q->timeout_ms <= 0 || q->timeout_ms > SEND_TIMEOUT_MAX_MS) {
            result.error = "invalid_timeout";
            goto done;
        }
        // An empty prompt is not a turn, and the hub answers 400 for one: the
        // first message is what makes this a conversation.
        result.error = "invalid_text";
        if (!q->text || !*q->text || strlen(q->text) > TEXT_LIMIT) goto done;
        snprintf(query, sizeof query, "timeout_ms=%ld", q->timeout_ms);
        quoted = json_escape(q->text);
        if (!quoted) goto done;
        if (q->cwd && *q->cwd) {
            if (strlen(q->cwd) > TEXT_LIMIT) { result.error = "invalid_target"; goto done; }
            char *quoted_cwd = json_escape(q->cwd);
            if (!quoted_cwd) goto done;
            size_t need = strlen(quoted) + strlen(quoted_cwd) + 32;
            payload = malloc(need);
            if (!payload) { free(quoted_cwd); goto done; }
            snprintf(payload, need, "{\"cwd\":\"%s\",\"text\":\"%s\"}", quoted_cwd, quoted);
            free(quoted_cwd);
        } else {
            size_t need = strlen(quoted) + 16;
            payload = malloc(need);
            if (!payload) goto done;
            snprintf(payload, need, "{\"text\":\"%s\"}", quoted);
        }
    } else {
        result.error = "invalid_target";
        if (!segment_ok(q->agent) || !segment_ok(q->id)) goto done;
        escaped_agent = curl_easy_escape(NULL, q->agent, 0);
        escaped_id = curl_easy_escape(NULL, q->id, 0);
        if (!escaped_agent || !escaped_id) goto done;
        if (q->kind == KIND_TRANSCRIPT) {
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents/%s/sessions/%s/transcript", (int)n, path, escaped_agent, escaped_id);
            snprintf(query, sizeof query, "limit=0&expand=1");
        } else {
            if (q->timeout_ms <= 0 || q->timeout_ms > SEND_TIMEOUT_MAX_MS) {
                result.error = "invalid_timeout";
                goto done;
            }
            // An empty prompt is not a turn: the hub answers 400 for it
            // (internal/hub trims), so refusing here costs nothing and keeps
            // the error identifier stable.
            if (!q->text || !*q->text || strlen(q->text) > TEXT_LIMIT) {
                result.error = "invalid_text";
                goto done;
            }
            snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents/%s/sessions/%s/send", (int)n, path, escaped_agent, escaped_id);
            snprintf(query, sizeof query, "timeout_ms=%ld", q->timeout_ms);
            quoted = json_escape(q->text);
            if (!quoted) goto done;
            size_t need = strlen(quoted) + 16;
            payload = malloc(need);
            if (!payload) goto done;
            snprintf(payload, need, "{\"text\":\"%s\"}", quoted);
        }
    }
    result.error = "invalid_url";
    if (curl_url_set(url, CURLUPART_PATH, endpoint, 0) ||
        (query[0] && curl_url_set(url, CURLUPART_QUERY, query, 0)) ||
        curl_url_get(url, CURLUPART_URL, &full, 0)) goto done;
    if (q->token) {
        result.error = "invalid_token";
        size_t token_len = strlen(q->token);
        if (!token_len || token_len > 8192) goto done;
        for (size_t i = 0; i < token_len; i++) if ((unsigned char)q->token[i] <= 32 || (unsigned char)q->token[i] >= 127) goto done;
        char auth[8220];
        snprintf(auth, sizeof auth, "Authorization: Bearer %s", q->token);
        headers = curl_slist_append(NULL, auth);
        memset(auth, 0, sizeof auth);
    }
    if (payload) headers = curl_slist_append(headers, "Content-Type: application/json");
    if (q->kind == KIND_EVENTS) {
        // The header, not ?last_id=: this client can set one, and a header does
        // not put the resume point (or anything else) in a URL a proxy logs.
        headers = curl_slist_append(headers, "Accept: text/event-stream");
        if (q->last_id > 0) {
            char since[48];
            snprintf(since, sizeof since, "Last-Event-ID: %ld", q->last_id);
            headers = curl_slist_append(headers, since);
        }
    }
    result.error = "unreachable";
    curl = curl_easy_init();
    // headers is NULL for /healthz: that request carries no credential.
    if (!curl || (q->token && !headers)) goto done;
    curl_easy_setopt(curl, CURLOPT_URL, full);
    curl_easy_setopt(curl, CURLOPT_HTTPHEADER, headers);
    curl_easy_setopt(curl, CURLOPT_FOLLOWLOCATION, 0L);
    curl_easy_setopt(curl, CURLOPT_PROTOCOLS_STR, "http,https");
    curl_easy_setopt(curl, CURLOPT_CONNECTTIMEOUT_MS, 3000L);
    curl_easy_setopt(curl, CURLOPT_TIMEOUT_MS,
                     q->kind == KIND_SEND || q->kind == KIND_CREATE ? q->timeout_ms + SEND_GRACE_MS
                     : q->kind == KIND_EVENTS ? q->wait_ms
                     : 10000L);
    curl_easy_setopt(curl, CURLOPT_NOSIGNAL, 1L);
    if (payload) {
        curl_easy_setopt(curl, CURLOPT_POST, 1L);
        curl_easy_setopt(curl, CURLOPT_POSTFIELDS, payload);
        curl_easy_setopt(curl, CURLOPT_POSTFIELDSIZE, (long)strlen(payload));
    }
    curl_easy_setopt(curl, CURLOPT_WRITEFUNCTION, receive);
    curl_easy_setopt(curl, CURLOPT_WRITEDATA, &t);
    curl_easy_setopt(curl, CURLOPT_NOPROGRESS, 0L);
    curl_easy_setopt(curl, CURLOPT_XFERINFOFUNCTION, progress);
    curl_easy_setopt(curl, CURLOPT_XFERINFODATA, &t);
    if (q->kind == KIND_EVENTS) {
        curl_easy_setopt(curl, CURLOPT_HEADERFUNCTION, head);
        curl_easy_setopt(curl, CURLOPT_HEADERDATA, &t);
    }
    CURLcode code = curl_easy_perform(curl);
    if (code == CURLE_OK) {
        curl_easy_getinfo(curl, CURLINFO_RESPONSE_CODE, &result.status);
        result.body = t.data ? t.data : strdup("");
        t.data = NULL;
        result.error = result.body ? NULL : "unreachable";
    } else if ((code == CURLE_OPERATION_TIMEDOUT || (code == CURLE_WRITE_ERROR && t.done)) &&
               q->kind == KIND_EVENTS && t.status == 200) {
        // The deadline, or the frame boundary that ended the batch early, is
        // how a batch ends. What arrived is the answer, and a batch that saw
        // nothing is an empty one, not a failure.
        result.status = t.status;
        result.body = t.data ? t.data : strdup("");
        t.data = NULL;
        result.error = result.body ? NULL : "unreachable";
    } else if (q->kind == KIND_EVENTS && t.status == 200 && t.size > 0 && !t.oversized) {
        // The connection died mid-stream (a proxy, a hub restart, a network
        // that went away). What arrived is not lost: every complete frame in it
        // is a frame the caller would otherwise have to be sent again, and the
        // one that was cut in half is not in it (the caller resumes after the
        // last id it got). Reporting this as "unreachable" instead would throw
        // away the frames and, worse, look like a hub that cannot be reached.
        result.status = t.status;
        result.body = t.data ? t.data : strdup("");
        t.data = NULL;
        result.error = result.body ? NULL : "unreachable";
    } else if (t.oversized) result.error = "too_large";
    else if (code == CURLE_ABORTED_BY_CALLBACK) result.error = "cancelled";
    else if (code == CURLE_OPERATION_TIMEDOUT) result.error = "timeout";
 done:
    free(t.data);
    free(payload);
    free(quoted);
    if (curl) curl_easy_cleanup(curl);
    curl_slist_free_all(headers);
    curl_free(escaped_agent); curl_free(escaped_id);
    curl_free(full); curl_free(scheme); curl_free(host); curl_free(path);
    if (url) curl_url_cleanup(url);
    return result;
}

roost_response roost_sessions(const char *base, const char *token,
                             bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .kind = KIND_SESSIONS};
    return exchange(&q, cancelled, context);
}
roost_response roost_transcript(const char *base, const char *token,
                               const char *agent, const char *id,
                               bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .id = id,
                   .kind = KIND_TRANSCRIPT};
    return exchange(&q, cancelled, context);
}
roost_response roost_health(const char *base,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .kind = KIND_HEALTH};
    return exchange(&q, cancelled, context);
}
roost_response roost_agents(const char *base, const char *token,
                           bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .kind = KIND_AGENTS};
    return exchange(&q, cancelled, context);
}
roost_response roost_events(const char *base, const char *token, long last_id,
                            long wait_ms,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .kind = KIND_EVENTS,
                   .last_id = last_id < 0 ? 0 : last_id, .wait_ms = wait_ms};
    if (q.wait_ms < EVENT_WAIT_MIN_MS) q.wait_ms = EVENT_WAIT_MIN_MS;
    if (q.wait_ms > EVENT_WAIT_MAX_MS) q.wait_ms = EVENT_WAIT_MAX_MS;
    return exchange(&q, cancelled, context);
}
roost_response roost_clarify(const char *base, const char *token, const char *id,
                            const char *answers,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .id = id, .text = answers,
                   .kind = KIND_CLARIFY};
    return exchange(&q, cancelled, context);
}
roost_response roost_value(const char *base, const char *token, const char *id,
                          const char *text,
                          bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .id = id, .text = text,
                   .kind = KIND_VALUE};
    return exchange(&q, cancelled, context);
}
roost_response roost_interrupt(const char *base, const char *token, const char *id,
                              bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .id = id, .kind = KIND_INTERRUPT};
    return exchange(&q, cancelled, context);
}
roost_response roost_approvals(const char *base, const char *token,
                              bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .kind = KIND_APPROVALS};
    return exchange(&q, cancelled, context);
}
roost_response roost_approve(const char *base, const char *token, const char *id,
                            const char *choice,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .id = id, .choice = choice,
                   .kind = KIND_APPROVE};
    return exchange(&q, cancelled, context);
}
roost_response roost_search(const char *base, const char *token, const char *agent,
                           const char *query, long limit,
                           bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .text = query,
                   .kind = KIND_SEARCH,
                   .search_limit = limit < 0 ? 0 : limit};
    return exchange(&q, cancelled, context);
}
roost_response roost_screen(const char *base, const char *token, const char *agent,
                            const char *id, long lines,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .id = id,
                   .kind = KIND_SCREEN, .lines = lines < 0 ? 0 : lines};
    return exchange(&q, cancelled, context);
}
roost_response roost_keys(const char *base, const char *token, const char *agent,
                         const char *id, const char *text, const char *keys,
                         bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .id = id,
                   .text = text, .keys = keys, .kind = KIND_KEYS};
    return exchange(&q, cancelled, context);
}
roost_response roost_create(const char *base, const char *token, const char *agent,
                            const char *cwd, const char *text, long timeout_ms,
                            bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .text = text,
                   .cwd = cwd, .kind = KIND_CREATE, .timeout_ms = timeout_ms};
    return exchange(&q, cancelled, context);
}

roost_response roost_send(const char *base, const char *token,
                         const char *agent, const char *id, const char *text,
                         long timeout_ms,
                         bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .id = id,
                   .text = text, .kind = KIND_SEND, .timeout_ms = timeout_ms};
    return exchange(&q, cancelled, context);
}
