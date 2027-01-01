package search

import (
	"fmt"
	"strings"
)

// Query is a parsed search string such as:
//
//	status:open component:editor crash on save
//
// field:value pairs become exact filters, a leading "-" excludes, and the
// remaining words are full-text matched against title and description.
type Query struct {
	Filters  map[string][]string
	Excludes map[string][]string
	Text     string
}

var filterFields = map[string]bool{"status": true, "priority": true, "component": true, "assignee": true, "reporter": true}

func Parse(s string) (Query, error) {
	q := Query{Filters: map[string][]string{}, Excludes: map[string][]string{}}
	var words []string
	for _, tok := range tokenize(s) {
		neg := strings.HasPrefix(tok, "-")
		field, value, ok := strings.Cut(strings.TrimPrefix(tok, "-"), ":")
		if !ok {
			words = append(words, tok)
			continue
		}
		field = strings.ToLower(field)
		if !filterFields[field] {
			return q, fmt.Errorf("unknown field %q (use status, priority, component, assignee, reporter)", field)
		}
		value = strings.Trim(value, `"`)
		if value == "" {
			return q, fmt.Errorf("empty value for %q", field)
		}
		if neg {
			q.Excludes[field] = append(q.Excludes[field], value)
		} else {
			q.Filters[field] = append(q.Filters[field], value)
		}
	}
	q.Text = strings.Join(words, " ")
	return q, nil
}

// tokenize splits on spaces but keeps quoted sections together: component:"code editor".
func tokenize(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case r == ' ' && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// toOpenSearch builds the bool query: filters in "filter" (no scoring, cacheable),
// exclusions in "must_not", free text in "must".
func (q Query) toOpenSearch() map[string]any {
	boolQ := map[string]any{}
	var filter, mustNot []any
	for f, vals := range q.Filters {
		filter = append(filter, map[string]any{"terms": map[string]any{f: vals}})
	}
	for f, vals := range q.Excludes {
		mustNot = append(mustNot, map[string]any{"terms": map[string]any{f: vals}})
	}
	if len(filter) > 0 {
		boolQ["filter"] = filter
	}
	if len(mustNot) > 0 {
		boolQ["must_not"] = mustNot
	}
	if q.Text != "" {
		boolQ["must"] = []any{map[string]any{"multi_match": map[string]any{
			"query": q.Text, "fields": []string{"title^2", "description"}, "operator": "and",
		}}}
	}
	if len(boolQ) == 0 {
		return map[string]any{"match_all": map[string]any{}}
	}
	return map[string]any{"bool": boolQ}
}
