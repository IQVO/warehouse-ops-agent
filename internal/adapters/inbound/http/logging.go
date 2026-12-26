package http

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// sanitizeForLog strips CR/LF from an attacker-controlled value (here, the
// raw request path) before it is written to a log line. Without this, a
// crafted path segment containing an encoded newline could forge a fake
// log entry that appears to be a separate, legitimate line (CWE-117 log
// injection) once the log record reaches a downstream viewer/aggregator
// that doesn't preserve slog's JSON string escaping. Mirrors the same
// helper in every other fleet context's inbound/http package (e.g.
// inventory-storage's logging.go) — kept package-local rather than
// shared, per this repo's own hexagonal-adapter independence precedent
// (see internal/adapters/inbound/mcp/mapping.go's doc comment).
func sanitizeForLog(s string) string {
	return strings.NewReplacer("\n", "", "\r", "").Replace(s)
}

// isProbe reports a kubelet probe request. Probes fire every few seconds per
// pod and are excluded from spans, RED metrics and request logs.
func isProbe(r *http.Request) bool {
	return r.URL.Path == "/healthz" || r.URL.Path == "/readyz"
}

// skipProbes applies mw to every request except the probes.
func skipProbes(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		instrumented := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isProbe(r) {
				next.ServeHTTP(w, r)
				return
			}
			instrumented.ServeHTTP(w, r)
		})
	}
}

// RequestLogger returns chi middleware that logs each request at Info
// level (Error for 5xx responses) with method, path, status, duration,
// response size, and the chi request ID — the standard-metrics-convention
// middleware ADR-0010 names in its canonical chain
// (RequestID -> otelchi -> otelchimetric -> RequestLogger -> Recoverer)
// but which this adapter never actually registered.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isProbe(r) {
				next.ServeHTTP(w, r)
				return
			}
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()

			next.ServeHTTP(ww, r)

			duration := time.Since(start)
			attrs := []any{
				"method", sanitizeForLog(r.Method),
				"path", sanitizeForLog(r.URL.Path),
				"status", ww.Status(),
				"duration_ms", duration.Milliseconds(),
				"bytes", ww.BytesWritten(),
				"request_id", sanitizeForLog(middleware.GetReqID(r.Context())),
			}

			// *Context variants, not the bare ones: the request context is
			// what carries the active span, and the telemetry slog handler
			// reads trace_id/span_id off it.
			if ww.Status() >= http.StatusInternalServerError {
				logger.ErrorContext(r.Context(), "http request", attrs...)
			} else {
				logger.InfoContext(r.Context(), "http request", attrs...)
			}
		})
	}
}
