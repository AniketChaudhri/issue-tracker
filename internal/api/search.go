package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/httpx"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	"github.com/AniketChaudhri/issue-tracker/internal/search"
)

// maxWindow is OpenSearch's default index.max_result_window: from+size
// beyond it is rejected, so OFFSET-style paging has a hard wall.
const maxWindow = 10000

// POST /api/v1/search {"query": "...", "limit": 25}
// Runs the search, returns the first page and facets, and creates a search
// session so the client can fetch later pages by session ID.
func (s *Server) startSearch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if !decode(w, r, &body) {
		return
	}
	q, err := search.Parse(body.Query)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	limit := clampLimit(body.Limit)
	res, err := s.deps.Search.Search(r.Context(), q, 0, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	u, _ := reqctx.UserFrom(r.Context())
	id := s.sessions.put(searchSession{query: q, raw: body.Query, owner: u.Login, total: res.Total})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"session_id": id, "query": body.Query, "offset": 0, "limit": limit,
		"total": res.Total, "hits": res.Hits, "facets": res.Facets,
	})
}

// GET /api/v1/search/{session}?offset=N&limit=M re-runs the session's query
// for another page.
func (s *Server) searchPage(w http.ResponseWriter, r *http.Request) {
	u, _ := reqctx.UserFrom(r.Context())
	sess, ok := s.sessions.get(r.PathValue("session"))
	if !ok || sess.owner != u.Login {
		httpx.WriteError(w, http.StatusNotFound, "search session not found or expired")
		return
	}
	offset := atoi(r.URL.Query().Get("offset"))
	limit := clampLimit(atoi(r.URL.Query().Get("limit")))
	if offset < 0 || offset+limit > maxWindow {
		httpx.WriteError(w, http.StatusBadRequest, "page is too deep; narrow the query")
		return
	}
	res, err := s.deps.Search.Search(r.Context(), sess.query, offset, limit)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"session_id": r.PathValue("session"), "query": sess.raw, "offset": offset, "limit": limit,
		"total": res.Total, "hits": res.Hits,
	})
}

func clampLimit(n int) int {
	if n <= 0 || n > 100 {
		return 25
	}
	return n
}

type searchSession struct {
	query   search.Query
	raw     string
	owner   string
	total   int
	created time.Time
}

// sessionStore keeps search sessions in this process's memory. Each API node
// has its own map: a session created on one node does not exist on another,
// and all sessions vanish on restart.
type sessionStore struct {
	mu  sync.Mutex
	m   map[string]searchSession
	ttl time.Duration
}

func newSessionStore(ttl time.Duration) *sessionStore {
	return &sessionStore{m: map[string]searchSession{}, ttl: ttl}
}

func (st *sessionStore) put(s searchSession) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	now := time.Now()
	s.created = now
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, v := range st.m { // sweep expired sessions on every insert
		if now.Sub(v.created) > st.ttl {
			delete(st.m, k)
		}
	}
	st.m[id] = s
	return id
}

func (st *sessionStore) get(id string) (searchSession, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	s, ok := st.m[id]
	if !ok || time.Since(s.created) > st.ttl {
		return searchSession{}, false
	}
	return s, true
}
