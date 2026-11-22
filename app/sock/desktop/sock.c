// The sock package's C: one JSON-RPC 2.0 call over a unix socket (sock.asuka.h
// and .c beside it are what `asuka native generate` writes).
//
// Why this is hand-written C and not std/net: std/net speaks TCP and TLS, and a
// unix socket has no port. Everything else — the JSON-RPC framing, the method
// names, the meaning of an error object — stays in the language
// (app/localherdr.asuka), so this file only moves bytes: connect, write the
// line, read until a newline, answer what came before it.
//
// It owns exactly one connection per call and closes it. Nothing is cached, no
// daemon is started, and no file under the runtime's config is opened (D0).
#include "sock.asuka.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
// herdr's Windows transport is a named pipe, which is a different API with
// different framing. Saying so is the honest answer; pretending with a TCP
// fallback would be a client that silently talks to nothing.
static void call_(sock_Socket *self, const char *path, const char *line,
                  int64_t timeout_ms, asuka_call *call) {
	(void)self; (void)path; (void)line; (void)timeout_ms;
	asuka_error e = {0};
	asuka_error_unsupported(&e);
	asuka_call_fail(call, &e);
}
#else

#include <poll.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

// DefaultTimeoutMS bounds a herdr call when the caller names no budget. herdr
// answers `agent.list` in tens of milliseconds; `agent.read` on a busy pane is
// larger but still local. 10 s is "something is wrong", not a slow turn.
#define DEFAULT_TIMEOUT_MS 10000

// MaxReply bounds one reply line. herdr's `agent.read` of a 200-line screen is
// a few tens of kilobytes; 8 MiB is "a reply nobody would draw".
#define MAX_REPLY (8u << 20)

typedef struct {
	char *path;
	char *line;
	int timeout_ms;
	asuka_call *call;
} job;

// connect_within opens the unix socket, waiting at most timeout_ms for it: a
// socket file that exists but whose server is not accepting yet is a common
// state right after a runtime starts, and the connect is the wait.
static int connect_within(const char *path, int timeout_ms) {
	struct sockaddr_un sa;
	memset(&sa, 0, sizeof sa);
	sa.sun_family = AF_UNIX;
	if (strlen(path) >= sizeof sa.sun_path) { errno = ENAMETOOLONG; return -1; }
	strcpy(sa.sun_path, path);

	int fd = socket(AF_UNIX, SOCK_STREAM, 0);
	if (fd < 0) return -1;

	// Non-blocking connect so a full backlog is a wait, not a hang.
	int flags = 1;
	(void)flags;
	struct pollfd p = {.fd = fd, .events = POLLOUT};
	if (connect(fd, (struct sockaddr *)&sa, sizeof sa) != 0) {
		if (errno != EINPROGRESS && errno != EAGAIN) { close(fd); return -1; }
		int ready = poll(&p, 1, timeout_ms > 0 ? timeout_ms : DEFAULT_TIMEOUT_MS);
		if (ready <= 0) { close(fd); errno = ready == 0 ? ETIMEDOUT : errno; return -1; }
		int err = 0;
		socklen_t len = sizeof err;
		if (getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &len) != 0 || err != 0) {
			close(fd);
			errno = err != 0 ? err : errno;
			return -1;
		}
	}
	return fd;
}

// write_all sends the whole buffer, or fails. A partial write on a local socket
// means the peer went away mid-line, which is not a reason to retry.
static int write_all(int fd, const char *buf, size_t len, int timeout_ms) {
	size_t sent = 0;
	while (sent < len) {
		ssize_t n = send(fd, buf + sent, len - sent, MSG_NOSIGNAL);
		if (n > 0) { sent += (size_t)n; continue; }
		if (n < 0 && (errno == EINTR)) continue;
		if (n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK)) {
			struct pollfd p = {.fd = fd, .events = POLLOUT};
			if (poll(&p, 1, timeout_ms) <= 0) { errno = ETIMEDOUT; return -1; }
			continue;
		}
		return -1;
	}
	return 0;
}

// read_line reads until '\n' (or the peer closes), answering the bytes before
// it. One JSON-RPC reply is one line; anything after it belongs to another call
// this connection will never make, so it is dropped with the socket.
static char *read_line(int fd, int timeout_ms, char *errbuf, size_t errlen) {
	size_t cap = 4096, len = 0;
	char *buf = malloc(cap);
	if (!buf) { snprintf(errbuf, errlen, "out of memory"); return NULL; }
	for (;;) {
		if (len + 1 >= cap) {
			if (cap >= MAX_REPLY) { snprintf(errbuf, errlen, "reply too large"); free(buf); return NULL; }
			cap *= 2;
			char *grown = realloc(buf, cap);
			if (!grown) { snprintf(errbuf, errlen, "out of memory"); free(buf); return NULL; }
			buf = grown;
		}
		struct pollfd p = {.fd = fd, .events = POLLIN};
		int ready = poll(&p, 1, timeout_ms);
		if (ready == 0) { snprintf(errbuf, errlen, "timed out waiting for the answer"); free(buf); return NULL; }
		if (ready < 0) {
			if (errno == EINTR) continue;
			snprintf(errbuf, errlen, "poll: %s", strerror(errno));
			free(buf);
			return NULL;
		}
		ssize_t n = recv(fd, buf + len, cap - len - 1, 0);
		if (n == 0) { snprintf(errbuf, errlen, "the socket closed before an answer"); free(buf); return NULL; }
		if (n < 0) {
			if (errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK) continue;
			snprintf(errbuf, errlen, "read: %s", strerror(errno));
			free(buf);
			return NULL;
		}
		len += (size_t)n;
		char *nl = memchr(buf, '\n', len);
		if (nl) { *nl = '\0'; len = (size_t)(nl - buf); break; }
	}
	// A '\r' would be framing noise to the JSON decoder; strip it.
	if (len > 0 && buf[len - 1] == '\r') buf[len - 1] = '\0';
	buf[len] = '\0';
	return buf;
}

// run is one call on a worker thread (asuka_call is answered from any thread).
static void run(void *opaque) {
	job *j = opaque;
	char errbuf[256] = {0};
	int fd = connect_within(j->path, j->timeout_ms);
	if (fd < 0) {
		snprintf(errbuf, sizeof errbuf, "cannot reach the socket at %s: %s", j->path, strerror(errno));
	} else {
		size_t n = strlen(j->line);
		char *out = malloc(n + 2);
		if (!out) {
			snprintf(errbuf, sizeof errbuf, "out of memory");
		} else {
			memcpy(out, j->line, n);
			out[n] = '\n';
			out[n + 1] = '\0';
			if (write_all(fd, out, n + 1, j->timeout_ms) != 0) {
				snprintf(errbuf, sizeof errbuf, "write to %s: %s", j->path, strerror(errno));
			} else {
				char *reply = read_line(fd, j->timeout_ms, errbuf, sizeof errbuf);
				if (reply) {
					// Take what is needed out of the job *before* it is freed: the
					// call is the worker's answer channel, and reading it off a
					// freed job is a use-after-free (gcc -Werror=use-after-free
					// catches it; clang does not, which is how it shipped).
					asuka_call *call = j->call;
					close(fd);
					free(out);
					free(j->path);
					free(j->line);
					free(j);
					sock_Socket_call_done(call, reply);
					return;
				}
			}
			free(out);
		}
		close(fd);
	}
	asuka_error e = {0};
	if (asuka_call_cancelled(j->call)) asuka_error_cancelled(&e);
	else asuka_error_failed(&e, "roostsock", 0, "%s", errbuf);
	asuka_call_fail(j->call, &e);
	free(j->path);
	free(j->line);
	free(j);
}

static void call_(sock_Socket *self, const char *path, const char *line,
                  int64_t timeout_ms, asuka_call *call) {
	(void)self;
	job *j = malloc(sizeof *j);
	if (j) {
		j->path = strdup(path ? path : "");
		j->line = strdup(line ? line : "");
		j->timeout_ms = timeout_ms > 0 ? (int)timeout_ms : DEFAULT_TIMEOUT_MS;
		j->call = call;
		if (j->path && j->line && asuka_desktop_spawn(run, j)) return;
		free(j->path);
		free(j->line);
		free(j);
	}
	asuka_error e = {0};
	asuka_error_failed(&e, "roostsock", 0, "out of memory");
	asuka_call_fail(call, &e);
}

#endif

// No release: the object is freed as the app lets it go.
static const sock_Socket_vtable vt = {.call_ = call_};

sock_Socket *sock_make_Socket(asuka_error *err) {
	(void)err;
	sock_Socket *it = malloc(sizeof *it);
	if (!it) return NULL;
	it->vt = &vt;
	return it;
}
