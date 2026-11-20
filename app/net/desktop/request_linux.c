#include "request.h"
#include <curl/curl.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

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

static pthread_once_t curl_once = PTHREAD_ONCE_INIT;
static void init_curl(void) { curl_global_init(CURL_GLOBAL_DEFAULT); }
typedef struct {
    char *data; size_t size; bool oversized;
    bool (*cancelled)(void *); void *context;
} transfer;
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
    KIND_AGENTS = 4,
};

typedef struct {
    const char *base, *token, *agent, *id, *text;
    int kind;
    long timeout_ms;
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
    transfer t = {.cancelled = cancelled, .context = context};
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
    if (n > 8192) goto done;
    char query[64] = "";
    if (q->kind == KIND_HEALTH) {
        // The public liveness probe: /healthz, no credential.
        snprintf(endpoint, sizeof endpoint, "%.*s/healthz", (int)n, path);
    } else if (q->kind == KIND_SESSIONS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/sessions", (int)n, path);
        snprintf(query, sizeof query, "limit=0");
    } else if (q->kind == KIND_AGENTS) {
        snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/agents", (int)n, path);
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
                     q->kind == KIND_SEND ? q->timeout_ms + SEND_GRACE_MS : 10000L);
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
    CURLcode code = curl_easy_perform(curl);
    if (code == CURLE_OK) {
        curl_easy_getinfo(curl, CURLINFO_RESPONSE_CODE, &result.status);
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
roost_response roost_send(const char *base, const char *token,
                         const char *agent, const char *id, const char *text,
                         long timeout_ms,
                         bool (*cancelled)(void *), void *context) {
    call_args q = {.base = base, .token = token, .agent = agent, .id = id,
                   .text = text, .kind = KIND_SEND, .timeout_ms = timeout_ms};
    return exchange(&q, cancelled, context);
}
