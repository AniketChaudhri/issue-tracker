package httpx

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRequestIDReusesValidHeader(t *testing.T) {
	var seen string
	h := RequestID("node-a")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = reqctx.RequestID(r.Context())
	}))
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-ID", "abc-123")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if seen != "abc-123" || rec.Header().Get("X-Request-ID") != "abc-123" {
		t.Fatalf("request id not propagated: ctx=%q header=%q", seen, rec.Header().Get("X-Request-ID"))
	}
	if rec.Header().Get("X-Served-By") != "node-a" {
		t.Fatal("missing X-Served-By")
	}
}

func TestRequestIDReplacesInvalidHeader(t *testing.T) {
	var seen string
	h := RequestID("n")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = reqctx.RequestID(r.Context())
	}))
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Request-ID", "bad id\nwith newline")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(seen) != 32 {
		t.Fatalf("expected a generated 32-char id, got %q", seen)
	}
}

func TestRecoverReturns500(t *testing.T) {
	h := Recover(quiet)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("boom") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestAuth(t *testing.T) {
	lookup := func(_ context.Context, token string) (reqctx.User, error) {
		if token == "good" {
			return reqctx.User{ID: 7, Login: "alice"}, nil
		}
		return reqctx.User{}, domain.ErrNotFound
	}
	var user string
	h := Auth(lookup, quiet)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := reqctx.UserFrom(r.Context())
		user = u.Login
	}))

	for _, tc := range []struct {
		header string
		want   int
	}{
		{"", http.StatusUnauthorized},
		{"Bearer nope", http.StatusUnauthorized},
		{"Bearer good", http.StatusOK},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("header %q: code = %d, want %d", tc.header, rec.Code, tc.want)
		}
	}
	if user != "alice" {
		t.Fatalf("user not set in context: %q", user)
	}
}

func TestObserveRecordsRoutePattern(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	rec := httptest.NewRecorder()
	Observe(quiet)(mux).ServeHTTP(rec, httptest.NewRequest("GET", "/things/42", nil))
	if rec.Code != 204 {
		t.Fatalf("code = %d", rec.Code)
	}
	if got := routeLabel("GET /things/{id}"); got != "/things/{id}" {
		t.Fatalf("routeLabel = %q", got)
	}
}
