// Package api wires routes to handlers. Handlers parse the request, call the
// service, and map errors to HTTP status codes. No business rules live here.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/httpx"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	"github.com/AniketChaudhri/issue-tracker/internal/search"
	"github.com/AniketChaudhri/issue-tracker/internal/service"
	"github.com/AniketChaudhri/issue-tracker/internal/store"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Searcher interface {
	Search(ctx context.Context, q search.Query, from, size int) (search.Result, error)
}

type Deps struct {
	Node           string
	Issues         *service.Issues
	Search         Searcher
	LookupUser     httpx.UserLookup
	Ready          func(ctx context.Context) error // dependency check for /readyz
	RequestTimeout time.Duration
	Log            *slog.Logger
}

type Server struct {
	deps     Deps
	sessions *sessionStore
	draining atomic.Bool
}

func New(d Deps) *Server {
	return &Server{deps: d, sessions: newSessionStore(30 * time.Minute)}
}

// Drain makes /readyz fail so the load balancer stops sending new requests
// while in-flight ones finish. Called when the process receives SIGTERM.
func (s *Server) Drain() { s.draining.Store(true) }

// Handler builds the full middleware chain around the router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	auth := httpx.Auth(s.deps.LookupUser, s.deps.Log)
	route := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, auth(h)) }

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.Handle("GET /metrics", promhttp.Handler())

	route("GET /api/v1/me", s.me)
	route("GET /api/v1/issues", s.listIssues)
	route("POST /api/v1/issues", s.createIssue)
	route("GET /api/v1/issues/{id}", s.getIssue)
	route("PATCH /api/v1/issues/{id}", s.updateIssue)
	route("GET /api/v1/issues/{id}/comments", s.listComments)
	route("POST /api/v1/issues/{id}/comments", s.addComment)
	route("POST /api/v1/search", s.startSearch)
	route("GET /api/v1/search/{session}", s.searchPage)

	// Outermost first: recover from panics, tag with a request ID, set a
	// deadline, then observe (metrics + access log) right around the router.
	return httpx.Chain(mux,
		httpx.Recover(s.deps.Log),
		httpx.RequestID(s.deps.Node),
		httpx.Timeout(s.deps.RequestTimeout),
		httpx.Observe(s.deps.Log),
	)
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.draining.Load() {
		httpx.WriteError(w, http.StatusServiceUnavailable, "draining")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.deps.Ready(ctx); err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Write([]byte("ready"))
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, _ := reqctx.UserFrom(r.Context())
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"id": u.ID, "login": u.Login})
}

func (s *Server) listIssues(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ListFilter{
		Status: q.Get("status"), Priority: q.Get("priority"),
		Component: q.Get("component"), Assignee: q.Get("assignee"),
		Offset: atoi(q.Get("offset")), Limit: atoi(q.Get("limit")),
	}
	issues, total, err := s.deps.Issues.List(r.Context(), f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"issues": issues, "total": total, "offset": f.Offset})
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request) {
	var n domain.NewIssue
	if !decode(w, r, &n) {
		return
	}
	issue, err := s.deps.Issues.Create(r.Context(), n)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, issue)
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	issue, err := s.deps.Issues.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, issue)
}

func (s *Server) updateIssue(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p domain.IssuePatch
	if !decode(w, r, &p) {
		return
	}
	issue, err := s.deps.Issues.Update(r.Context(), id, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, issue)
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cs, err := s.deps.Issues.Comments(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"comments": cs})
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if !decode(w, r, &body) {
		return
	}
	c, err := s.deps.Issues.Comment(r.Context(), id, body.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

// fail maps domain errors to status codes. Unknown errors are logged and
// hidden from the client.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not found")
	case errors.Is(err, domain.ErrVersionConflict):
		httpx.WriteError(w, http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrInvalid):
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		s.deps.Log.WarnContext(r.Context(), "request deadline exceeded", "err", err)
		httpx.WriteError(w, http.StatusGatewayTimeout, "request took too long")
	default:
		s.deps.Log.ErrorContext(r.Context(), "request failed", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
