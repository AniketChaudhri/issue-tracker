package domain

import (
	"errors"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestPatchApply(t *testing.T) {
	base := Issue{ID: 1, Title: "Crash on save", Status: StatusOpen, Priority: "p2", Version: 3}

	tests := []struct {
		name    string
		patch   IssuePatch
		wantErr error
		check   func(Issue) bool
	}{
		{"stale version is rejected", IssuePatch{Version: 2, Title: ptr("x")}, ErrVersionConflict, nil},
		{"title is trimmed", IssuePatch{Version: 3, Title: ptr("  New  ")}, nil, func(i Issue) bool { return i.Title == "New" }},
		{"empty title is invalid", IssuePatch{Version: 3, Title: ptr("  ")}, ErrInvalid, nil},
		{"bad priority is invalid", IssuePatch{Version: 3, Priority: ptr("p9")}, ErrInvalid, nil},
		{"open to in_progress is allowed", IssuePatch{Version: 3, Status: ptr(StatusInProgress)}, nil, func(i Issue) bool { return i.Status == StatusInProgress }},
		{"open to open is a no-op", IssuePatch{Version: 3, Status: ptr(StatusOpen)}, nil, func(i Issue) bool { return i.Status == StatusOpen }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.patch.Apply(base)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.check != nil && !tt.check(got) {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}
}

func TestTransitions(t *testing.T) {
	if CanTransition(StatusClosed, StatusInProgress) {
		t.Error("closed issues must be reopened before work starts")
	}
	if !CanTransition(StatusResolved, StatusOpen) {
		t.Error("resolved issues can be reopened")
	}
}

func TestNewIssueDefaults(t *testing.T) {
	n := NewIssue{Title: "Slow search"}
	if err := n.Validate(); err != nil {
		t.Fatal(err)
	}
	if n.Priority != "p2" || n.Component != "general" {
		t.Fatalf("defaults not applied: %+v", n)
	}
}
