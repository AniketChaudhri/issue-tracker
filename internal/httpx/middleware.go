// Package httpx holds the HTTP middleware chain.
//
// A middleware is func(http.Handler) http.Handler: it gets the next handler
// and returns a handler that runs code before and after calling it. Wrapping
// them builds an onion; the request goes in through every layer and the
// response comes back out through them in reverse.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/metrics"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
)

type Middleware func(http.Handler) http.Handler

// Chain applies middleware so the first one listed is the outermost layer.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// RequestID reuses the ID nginx sent in X-Request-ID (so nginx and app logs
// share it), or makes one. It goes into the context and the response headers.
func RequestID(node string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-ID")
			if !validRequestID.MatchString(id) {
				id = newID()
			}
			w.Header().Set("X-Request-ID", id)
			w.Header().Set("X-Served-By", node)
			next.ServeHTTP(w, r.WithContext(reqctx.WithRequestID(r.Context(), id)))
		})
	}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Recover turns a panic in any handler into a 500 instead of crashing the
// process (net/http would otherwise kill the connection and log a stack).
func Recover(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler {
						panic(v)
					}
					log.ErrorContext(r.Context(), "panic", "panic", v, "stack", string(debug.Stack()))
					WriteError(w, http.StatusInternalServerError, "internal error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// Timeout attaches a deadline to the request context. Every DB query, HTTP
// call and publish that receives this context gives up when it expires.
func Timeout(d time.Duration) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Observe records metrics and writes one access-log line per request. It must
// wrap the mux directly, because the mux sets r.Pattern (the route) on the
// request it receives, and Observe reads it after the handler returns.
func Observe(log *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			metrics.HTTPInFlight.Inc()
			defer metrics.HTTPInFlight.Dec()

			next.ServeHTTP(rec, r)

			route := routeLabel(r.Pattern)
			elapsed := time.Since(start)
			metrics.HTTPRequests.WithLabelValues(route, r.Method, strconv.Itoa(rec.status)).Inc()
			metrics.HTTPDuration.WithLabelValues(route, r.Method).Observe(elapsed.Seconds())
			if route == "/metrics" || route == "/healthz" || route == "/readyz" {
				return // probes every few seconds would drown the log
			}
			log.InfoContext(r.Context(), "request",
				"method", r.Method, "path", r.URL.Path, "route", route,
				"status", rec.status, "bytes", rec.bytes, "duration_ms", elapsed.Milliseconds(),
				"user_agent", r.UserAgent())
		})
	}
}

// routeLabel turns "GET /api/v1/issues/{id}" into "/api/v1/issues/{id}".
func routeLabel(pattern string) string {
	if pattern == "" {
		return "unmatched"
	}
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return path
	}
	return pattern
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status, s.wrote = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wrote = true
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// UserLookup resolves an API token to a user.
type UserLookup func(ctx context.Context, token string) (reqctx.User, error)

// Auth requires "Authorization: Bearer <token>" and puts the user in the context.
// It wraps individual routes, so health checks and metrics stay public.
func Auth(lookup UserLookup, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || token == "" {
				WriteError(w, http.StatusUnauthorized, "missing bearer token")
				return
			}
			u, err := lookup(r.Context(), token)
			if errors.Is(err, domain.ErrNotFound) {
				WriteError(w, http.StatusUnauthorized, "invalid token")
				return
			}
			if err != nil {
				log.ErrorContext(r.Context(), "auth lookup failed", "err", err)
				WriteError(w, http.StatusServiceUnavailable, "auth unavailable")
				return
			}
			next.ServeHTTP(w, r.WithContext(reqctx.WithUser(r.Context(), u)))
		})
	}
}
