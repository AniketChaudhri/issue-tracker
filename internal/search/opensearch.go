// Package search talks to OpenSearch over its plain JSON HTTP API.
// The DB is the source of truth; the index is a copy optimised for search,
// kept up to date asynchronously by the indexer.
package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
)

const Index = "issues"

type Client struct {
	base string
	http *http.Client
}

func NewClient(base string) *Client {
	return &Client{base: base, http: &http.Client{Timeout: 10 * time.Second}}
}

const mapping = `{
  "settings": {"number_of_shards": 1, "number_of_replicas": 0},
  "mappings": {"properties": {
    "title":       {"type": "text"},
    "description": {"type": "text"},
    "status":      {"type": "keyword"},
    "priority":    {"type": "keyword"},
    "component":   {"type": "keyword"},
    "reporter":    {"type": "keyword"},
    "assignee":    {"type": "keyword"},
    "created_at":  {"type": "date"},
    "updated_at":  {"type": "date"}
  }}
}`

// EnsureIndex creates the index if missing and reports whether it created it.
func (c *Client) EnsureIndex(ctx context.Context) (created bool, err error) {
	resp, err := c.do(ctx, http.MethodHead, "/"+Index, nil)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return false, nil
	}
	resp, err = c.do(ctx, http.MethodPut, "/"+Index, []byte(mapping))
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("create index: %s: %s", resp.Status, b)
	}
	return true, nil
}

func (c *Client) Ping(ctx context.Context) error {
	resp, err := c.do(ctx, http.MethodGet, "/_cluster/health", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("opensearch: %s", resp.Status)
	}
	return nil
}

// IndexIssue writes the document with an external version. OpenSearch rejects
// a write whose version is not newer than the stored one, so a late or
// duplicate event cannot overwrite newer data. Returns stale=true in that case.
func (c *Client) IndexIssue(ctx context.Context, i domain.Issue) (stale bool, err error) {
	body, _ := json.Marshal(i)
	path := fmt.Sprintf("/%s/_doc/%d?version=%d&version_type=external", Index, i.ID, i.Version)
	resp, err := c.do(ctx, http.MethodPut, path, body)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		return true, nil
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("index issue %d: %s: %s", i.ID, resp.Status, b)
	}
	return false, nil
}

// BulkIndex writes many documents in one request (used by the backfill).
func (c *Client) BulkIndex(ctx context.Context, issues []domain.Issue) error {
	var buf bytes.Buffer
	for _, i := range issues {
		fmt.Fprintf(&buf, `{"index":{"_index":%q,"_id":"%d","version":%d,"version_type":"external"}}`+"\n", Index, i.ID, i.Version)
		b, _ := json.Marshal(i)
		buf.Write(b)
		buf.WriteByte('\n')
	}
	resp, err := c.do(ctx, http.MethodPost, "/_bulk", buf.Bytes())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("bulk: %s: %s", resp.Status, b)
	}
	return nil
}

type Result struct {
	Total  int                       `json:"total"`
	Hits   []domain.Issue            `json:"hits"`
	Facets map[string]map[string]int `json:"facets"`
}

// Search runs the query with from/size paging (OpenSearch's OFFSET) and
// returns status, priority and component facets.
func (c *Client) Search(ctx context.Context, q Query, from, size int) (Result, error) {
	req := map[string]any{
		"query":            q.toOpenSearch(),
		"from":             from,
		"size":             size,
		"track_total_hits": true,
		"sort":             []any{"_score", map[string]string{"updated_at": "desc"}},
		"aggs": map[string]any{
			"status":    map[string]any{"terms": map[string]any{"field": "status"}},
			"priority":  map[string]any{"terms": map[string]any{"field": "priority"}},
			"component": map[string]any{"terms": map[string]any{"field": "component", "size": 20}},
		},
	}
	body, _ := json.Marshal(req)
	resp, err := c.do(ctx, http.MethodPost, "/"+Index+"/_search", body)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return Result{}, fmt.Errorf("search: %s: %s", resp.Status, b)
	}
	var raw struct {
		Hits struct {
			Total struct{ Value int } `json:"total"`
			Hits  []struct {
				Source domain.Issue `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
		Aggregations map[string]struct {
			Buckets []struct {
				Key   string `json:"key"`
				Count int    `json:"doc_count"`
			} `json:"buckets"`
		} `json:"aggregations"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return Result{}, err
	}
	res := Result{Total: raw.Hits.Total.Value, Hits: []domain.Issue{}, Facets: map[string]map[string]int{}}
	for _, h := range raw.Hits.Hits {
		res.Hits = append(res.Hits, h.Source)
	}
	for name, agg := range raw.Aggregations {
		res.Facets[name] = map[string]int{}
		for _, b := range agg.Buckets {
			res.Facets[name][b.Key] = b.Count
		}
	}
	return res, nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		ct := "application/json"
		if path == "/_bulk" {
			ct = "application/x-ndjson"
		}
		req.Header.Set("Content-Type", ct)
	}
	return c.http.Do(req)
}
