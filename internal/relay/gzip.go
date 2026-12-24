package relay

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// withGzip compresses the relay's own HTTP responses when the caller accepts
// gzip and the compressed body is actually smaller. WebSocket upgrades and the
// Hermes reverse proxy pass straight through: an upgrade cannot be buffered,
// and a proxied upstream may already be compressed (or streaming) without the
// relay encoding it twice.
func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if skipGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		// The representation depends on Accept-Encoding even when this caller
		// does not ask for gzip, so caches must key on it.
		addVary(w.Header(), "Accept-Encoding")
		if r.Method == http.MethodHead || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		next.ServeHTTP(gw, r)
		gw.finish()
	})
}

func skipGzip(r *http.Request) bool {
	// WebSocket (and any other protocol) upgrade must reach the handler with
	// its original ResponseWriter so the connection can be hijacked.
	if r.Header.Get("Upgrade") != "" {
		return true
	}
	for _, value := range r.Header.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	path := r.URL.Path
	return path == "/v1/hermes" ||
		strings.HasPrefix(path, "/v1/hermes/") ||
		strings.HasPrefix(path, "/v1/hermes-target/")
}

// acceptsGzip reports whether Accept-Encoding allows gzip with a non-zero
// quality, handling wildcard and q-values.
func acceptsGzip(header string) bool {
	explicitGzip := false
	gzipAllowed := false
	wildcardAllowed := false
	for _, item := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(item), ";")
		encoding := strings.ToLower(strings.TrimSpace(parts[0]))
		if encoding == "" {
			continue
		}
		q := 1.0
		for _, param := range parts[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil {
				q = 0
				continue
			}
			q = parsed
		}
		switch encoding {
		case "gzip":
			explicitGzip = true
			gzipAllowed = q > 0
		case "*":
			wildcardAllowed = q > 0
		}
	}
	if explicitGzip {
		return gzipAllowed
	}
	return wildcardAllowed
}

func addVary(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, token := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

// gzipResponseWriter buffers a response so the middleware can send the raw
// body whenever gzip would not make it smaller.
type gzipResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (w *gzipResponseWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.body.Write(p)
}

func (w *gzipResponseWriter) finish() {
	status := w.status
	if !w.wroteHeader {
		status = http.StatusOK
	}
	h := w.ResponseWriter.Header()
	raw := w.body.Bytes()
	bodyAllowed := status >= 200 && status != http.StatusNoContent && status != http.StatusNotModified

	payload := raw
	compressed := false
	if bodyAllowed && len(raw) > 0 && h.Get("Content-Encoding") == "" {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, writeErr := zw.Write(raw)
		closeErr := zw.Close()
		if writeErr == nil && closeErr == nil && buf.Len() < len(raw) {
			payload = buf.Bytes()
			compressed = true
		}
	}
	if h.Get("Content-Type") == "" && len(payload) > 0 && bodyAllowed {
		h.Set("Content-Type", http.DetectContentType(raw))
	}
	if compressed {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(payload)))
	} else if h.Get("Content-Length") != "" {
		// A handler may have set the raw length; keep it only when we send raw.
		h.Set("Content-Length", strconv.Itoa(len(payload)))
	}
	w.ResponseWriter.WriteHeader(status)
	if bodyAllowed && len(payload) > 0 {
		_, _ = w.ResponseWriter.Write(payload)
	}
}
