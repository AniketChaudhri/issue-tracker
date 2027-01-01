package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	"github.com/AniketChaudhri/issue-tracker/internal/search"
	"github.com/AniketChaudhri/issue-tracker/internal/service"
	"github.com/AniketChaudhri/issue-tracker/internal/store"
)

// fakeStore is an in-memory service.Store for handler tests.
type fakeStore struct {
	mu     sync.Mutex
	issues map[int64]domain.Issue
	nextID int64
}

func newFakeStore() *fakeStore { return &fakeStore{issues: map[int64]domain.Issue{}} }

func (f *fakeStore) UserIDByLogin(_ context.Context, login string) (int64, error) {
	if login == "bob" {
		return 2, nil
	}
	return 0, domain.ErrNotFound
}

func (f *fakeStore) CreateIssue(_ context.Context, n domain.NewIssue, reporterID int64, _ *int64) (domain.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	i := domain.Issue{ID: f.nextID, Title: n.Title, Status: domain.StatusOpen, Priority: n.Priority,
		Component: n.Component, Reporter: "alice", Assignee: n.Assignee, Version: 1, CreatedAt: time.Now()}
	f.issues[i.ID] = i
	return i, nil
}

func (f *fakeStore) GetIssue(_ context.Context, id int64) (domain.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, ok := f.issues[id]
	if !ok {
		return i, domain.ErrNotFound
	}
	return i, nil
}

func (f *fakeStore) SaveIssue(_ context.Context, i domain.Issue, expected int64, _ *int64) (domain.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.issues[i.ID].Version != expected {
		return i, domain.ErrVersionConflict
	}
	i.Version = expected + 1
	f.issues[i.ID] = i
	return i, nil
}

func (f *fakeStore) ListIssues(context.Context, store.ListFilter) ([]domain.Issue, int, error) {
	return nil, 0, nil
}
func (f *fakeStore) AddComment(context.Context, int64, int64, string) (domain.Comment, error) {
	return domain.Comment{}, nil
}
func (f *fakeStore) ListComments(context.Context, int64) ([]domain.Comment, error) { return nil, nil }

type fakePub struct {
	mu     sync.Mutex
	events []domain.IssueEvent
}

func (p *fakePub) Publish(_ context.Context, e domain.IssueEvent) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, e)
	return nil
}

type fakeSearch struct{}

func (fakeSearch) Search(context.Context, search.Query, int, int) (search.Result, error) {
	return search.Result{Total: 1, Hits: []domain.Issue{{ID: 1}}}, nil
}

func newTestServer(t *testing.T) (*httptest.Server, *fakePub) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pub := &fakePub{}
	srv := New(Deps{
		Node:   "test",
		Issues: service.NewIssues(newFakeStore(), pub, log),
		Search: fakeSearch{},
		LookupUser: func(_ context.Context, tok string) (reqctx.User, error) {
			if tok == "dev-alice" {
				return reqctx.User{ID: 1, Login: "alice"}, nil
			}
			return reqctx.User{}, domain.ErrNotFound
		},
		Ready:          func(context.Context) error { return nil },
		RequestTimeout: 5 * time.Second,
		Log:            log,
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, pub
}

func call(t *testing.T, ts *httptest.Server, method, path, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer dev-alice")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestCreateUpdateFlow(t *testing.T) {
	ts, pub := newTestServer(t)

	resp, issue := call(t, ts, "POST", "/api/v1/issues", `{"title":"Crash on save","assignee":"bob"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %v", resp.StatusCode, issue)
	}
	if resp.Header.Get("X-Request-ID") == "" {
		t.Error("missing X-Request-ID")
	}

	resp, _ = call(t, ts, "PATCH", "/api/v1/issues/1", `{"version":1,"status":"in_progress"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update: %d", resp.StatusCode)
	}

	// A second writer still holding version 1 must get a conflict.
	resp, _ = call(t, ts, "PATCH", "/api/v1/issues/1", `{"version":1,"title":"Stale edit"}`)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale update: %d, want 409", resp.StatusCode)
	}

	if len(pub.events) != 2 || pub.events[1].Version != 2 {
		t.Fatalf("events = %+v", pub.events)
	}
	if pub.events[0].RequestID == "" {
		t.Error("event should carry the request ID")
	}
}

func TestErrors(t *testing.T) {
	ts, _ := newTestServer(t)
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/v1/issues/99", "", http.StatusNotFound},
		{"GET", "/api/v1/issues/abc", "", http.StatusBadRequest},
		{"POST", "/api/v1/issues", `{"title":""}`, http.StatusBadRequest},
		{"POST", "/api/v1/issues", `{"title":"x","assignee":"nobody"}`, http.StatusBadRequest},
		{"POST", "/api/v1/search", `{"query":"owner:bob"}`, http.StatusBadRequest},
	}
	for _, c := range cases {
		resp, _ := call(t, ts, c.method, c.path, c.body)
		if resp.StatusCode != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, resp.StatusCode, c.want)
		}
	}

	resp, err := http.Get(ts.URL + "/api/v1/issues")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", resp.StatusCode)
	}
}

// Search sessions live in one node's memory. A second node (a second server
// here) does not know the session: this is the multi-node limitation.
func TestSearchSessionIsPerNode(t *testing.T) {
	nodeA, _ := newTestServer(t)
	nodeB, _ := newTestServer(t)

	_, res := call(t, nodeA, "POST", "/api/v1/search", `{"query":"status:open"}`)
	id, _ := res["session_id"].(string)
	if id == "" {
		t.Fatal("no session id")
	}
	if resp, _ := call(t, nodeA, "GET", "/api/v1/search/"+id+"?offset=25", ""); resp.StatusCode != 200 {
		t.Fatalf("same node: %d", resp.StatusCode)
	}
	if resp, _ := call(t, nodeB, "GET", "/api/v1/search/"+id+"?offset=25", ""); resp.StatusCode != 404 {
		t.Fatalf("other node: %d, want 404", resp.StatusCode)
	}
}
