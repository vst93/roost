#include "request.h"
#include <curl/curl.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define BODY_LIMIT (4 * 1024 * 1024)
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
roost_response roost_sessions(const char *base, const char *token,
                             bool (*cancelled)(void *), void *context) {
    pthread_once(&curl_once, init_curl);
    roost_response result = {0};
    CURLU *url = curl_url();
    char *scheme = NULL, *host = NULL, *path = NULL, *full = NULL;
    CURL *curl = NULL;
    struct curl_slist *headers = NULL;
    transfer t = {.cancelled = cancelled, .context = context};
    result.error = "invalid_url";
    if (!url || strlen(base) > 8192 || curl_url_set(url, CURLUPART_URL, base, 0)) goto done;
    if (has_part(url, CURLUPART_USER) || has_part(url, CURLUPART_PASSWORD) ||
        has_part(url, CURLUPART_QUERY) || has_part(url, CURLUPART_FRAGMENT)) goto done;
    if (curl_url_get(url, CURLUPART_SCHEME, &scheme, 0) ||
        curl_url_get(url, CURLUPART_HOST, &host, 0) ||
        curl_url_get(url, CURLUPART_PATH, &path, 0)) goto done;
    bool local = !strcmp(host, "127.0.0.1") || !strcmp(host, "[::1]");
    if (strcmp(scheme, "https") && (strcmp(scheme, "http") || !local)) goto done;
    size_t n = strlen(path);
    while (n && path[n - 1] == '/') n--;
    char endpoint[8300];
    if (n > 8192) goto done;
    snprintf(endpoint, sizeof endpoint, "%.*s/api/v1/sessions", (int)n, path);
    char query[80];
    snprintf(query, sizeof query, "limit=0");
    if (curl_url_set(url, CURLUPART_PATH, endpoint, 0) ||
        curl_url_set(url, CURLUPART_QUERY, query, 0) ||
        curl_url_get(url, CURLUPART_URL, &full, 0)) goto done;
    result.error = "invalid_token";
    size_t token_len = strlen(token);
    if (!token_len || token_len > 8192) goto done;
    for (size_t i = 0; i < token_len; i++) if ((unsigned char)token[i] <= 32 || (unsigned char)token[i] >= 127) goto done;
    char auth[8220];
    snprintf(auth, sizeof auth, "Authorization: Bearer %s", token);
    headers = curl_slist_append(NULL, auth);
    memset(auth, 0, sizeof auth);
    result.error = "unreachable";
    curl = curl_easy_init();
    if (!curl || !headers) goto done;
    curl_easy_setopt(curl, CURLOPT_URL, full);
    curl_easy_setopt(curl, CURLOPT_HTTPHEADER, headers);
    curl_easy_setopt(curl, CURLOPT_FOLLOWLOCATION, 0L);
    curl_easy_setopt(curl, CURLOPT_PROTOCOLS_STR, "http,https");
    curl_easy_setopt(curl, CURLOPT_CONNECTTIMEOUT_MS, 3000L);
    curl_easy_setopt(curl, CURLOPT_TIMEOUT_MS, 10000L);
    curl_easy_setopt(curl, CURLOPT_NOSIGNAL, 1L);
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
    if (curl) curl_easy_cleanup(curl);
    curl_slist_free_all(headers);
    curl_free(full); curl_free(scheme); curl_free(host); curl_free(path);
    if (url) curl_url_cleanup(url);
    return result;
}
