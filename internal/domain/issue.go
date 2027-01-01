// Package domain holds the core types and business rules. It has no
// dependencies on HTTP, SQL or queues, so the rules are easy to test.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type Status string

const (
	StatusOpen       Status = "open"
	StatusInProgress Status = "in_progress"
	StatusResolved   Status = "resolved"
	StatusClosed     Status = "closed"
)

// transitions lists which status changes are allowed.
var transitions = map[Status][]Status{
	StatusOpen:       {StatusInProgress, StatusResolved, StatusClosed},
	StatusInProgress: {StatusOpen, StatusResolved},
	StatusResolved:   {StatusClosed, StatusOpen},
	StatusClosed:     {StatusOpen},
}

var priorities = map[string]bool{"p0": true, "p1": true, "p2": true, "p3": true}

var (
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict: the issue was changed by someone else")
	ErrInvalid         = errors.New("invalid input")
)

type Issue struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      Status    `json:"status"`
	Priority    string    `json:"priority"`
	Component   string    `json:"component"`
	Reporter    string    `json:"reporter"`
	Assignee    string    `json:"assignee,omitempty"`
	Version     int64     `json:"version"` // bumped on every update (optimistic locking)
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Comment struct {
	ID        int64     `json:"id"`
	IssueID   int64     `json:"issue_id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type NewIssue struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Priority    string `json:"priority"`
	Component   string `json:"component"`
	Assignee    string `json:"assignee"`
}

// IssuePatch is a partial update. Nil fields are left unchanged.
// Version must match the stored version, or the update is rejected.
type IssuePatch struct {
	Version     int64   `json:"version"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Status      *Status `json:"status"`
	Priority    *string `json:"priority"`
	Component   *string `json:"component"`
	Assignee    *string `json:"assignee"`
}

func (n *NewIssue) Validate() error {
	n.Title = strings.TrimSpace(n.Title)
	if n.Title == "" || len(n.Title) > 200 {
		return fmt.Errorf("%w: title must be 1-200 characters", ErrInvalid)
	}
	if n.Priority == "" {
		n.Priority = "p2"
	}
	if !priorities[n.Priority] {
		return fmt.Errorf("%w: priority must be p0-p3", ErrInvalid)
	}
	if n.Component == "" {
		n.Component = "general"
	}
	return nil
}

// Apply checks the patch against the current issue and returns the updated copy.
func (p IssuePatch) Apply(cur Issue) (Issue, error) {
	if p.Version != cur.Version {
		return cur, ErrVersionConflict
	}
	next := cur
	if p.Title != nil {
		t := strings.TrimSpace(*p.Title)
		if t == "" || len(t) > 200 {
			return cur, fmt.Errorf("%w: title must be 1-200 characters", ErrInvalid)
		}
		next.Title = t
	}
	if p.Description != nil {
		next.Description = *p.Description
	}
	if p.Priority != nil {
		if !priorities[*p.Priority] {
			return cur, fmt.Errorf("%w: priority must be p0-p3", ErrInvalid)
		}
		next.Priority = *p.Priority
	}
	if p.Component != nil {
		next.Component = *p.Component
	}
	if p.Assignee != nil {
		next.Assignee = *p.Assignee
	}
	if p.Status != nil && *p.Status != cur.Status {
		if !CanTransition(cur.Status, *p.Status) {
			return cur, fmt.Errorf("%w: cannot move from %s to %s", ErrInvalid, cur.Status, *p.Status)
		}
		next.Status = *p.Status
	}
	return next, nil
}

func CanTransition(from, to Status) bool {
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// IssueEvent is published to the queue after an issue is created or changed.
// It carries only the ID and version: consumers re-read the issue from the DB,
// so a late or duplicate event can never overwrite newer data.
type IssueEvent struct {
	Type       string    `json:"type"` // "issue.upserted"
	IssueID    int64     `json:"issue_id"`
	Version    int64     `json:"version"`
	OccurredAt time.Time `json:"occurred_at"`
	RequestID  string    `json:"request_id"`
}
