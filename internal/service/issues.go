// Package service holds the use cases: it validates input, calls the store,
// and publishes events. Handlers stay thin; this is where behaviour is tested.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/metrics"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	"github.com/AniketChaudhri/issue-tracker/internal/store"
)

type Store interface {
	UserIDByLogin(ctx context.Context, login string) (int64, error)
	CreateIssue(ctx context.Context, n domain.NewIssue, reporterID int64, assigneeID *int64) (domain.Issue, error)
	GetIssue(ctx context.Context, id int64) (domain.Issue, error)
	SaveIssue(ctx context.Context, i domain.Issue, expectedVersion int64, assigneeID *int64) (domain.Issue, error)
	ListIssues(ctx context.Context, f store.ListFilter) ([]domain.Issue, int, error)
	AddComment(ctx context.Context, issueID, authorID int64, body string) (domain.Comment, error)
	ListComments(ctx context.Context, issueID int64) ([]domain.Comment, error)
}

type Publisher interface {
	Publish(ctx context.Context, e domain.IssueEvent) error
}

type Issues struct {
	store Store
	pub   Publisher
	log   *slog.Logger
}

func NewIssues(s Store, p Publisher, log *slog.Logger) *Issues {
	return &Issues{store: s, pub: p, log: log}
}

func (s *Issues) Create(ctx context.Context, n domain.NewIssue) (domain.Issue, error) {
	u, ok := reqctx.UserFrom(ctx)
	if !ok {
		return domain.Issue{}, errors.New("no authenticated user")
	}
	if err := n.Validate(); err != nil {
		return domain.Issue{}, err
	}
	assigneeID, err := s.resolveAssignee(ctx, n.Assignee)
	if err != nil {
		return domain.Issue{}, err
	}
	issue, err := s.store.CreateIssue(ctx, n, u.ID, assigneeID)
	if err != nil {
		return domain.Issue{}, err
	}
	s.publish(ctx, issue)
	return issue, nil
}

func (s *Issues) Update(ctx context.Context, id int64, p domain.IssuePatch) (domain.Issue, error) {
	cur, err := s.store.GetIssue(ctx, id)
	if err != nil {
		return cur, err
	}
	next, err := p.Apply(cur)
	if err != nil {
		return cur, err
	}
	assigneeID, err := s.resolveAssignee(ctx, next.Assignee)
	if err != nil {
		return cur, err
	}
	saved, err := s.store.SaveIssue(ctx, next, cur.Version, assigneeID)
	if err != nil {
		return cur, err
	}
	s.publish(ctx, saved)
	return saved, nil
}

func (s *Issues) Get(ctx context.Context, id int64) (domain.Issue, error) {
	return s.store.GetIssue(ctx, id)
}

func (s *Issues) List(ctx context.Context, f store.ListFilter) ([]domain.Issue, int, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 25
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	return s.store.ListIssues(ctx, f)
}

func (s *Issues) Comment(ctx context.Context, issueID int64, body string) (domain.Comment, error) {
	u, ok := reqctx.UserFrom(ctx)
	if !ok {
		return domain.Comment{}, errors.New("no authenticated user")
	}
	body = strings.TrimSpace(body)
	if body == "" || len(body) > 10000 {
		return domain.Comment{}, fmt.Errorf("%w: comment must be 1-10000 characters", domain.ErrInvalid)
	}
	if _, err := s.store.GetIssue(ctx, issueID); err != nil {
		return domain.Comment{}, err
	}
	return s.store.AddComment(ctx, issueID, u.ID, body)
}

func (s *Issues) Comments(ctx context.Context, issueID int64) ([]domain.Comment, error) {
	return s.store.ListComments(ctx, issueID)
}

func (s *Issues) resolveAssignee(ctx context.Context, login string) (*int64, error) {
	if login == "" {
		return nil, nil
	}
	id, err := s.store.UserIDByLogin(ctx, login)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, fmt.Errorf("%w: unknown assignee %q", domain.ErrInvalid, login)
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// publish tells the rest of the system that the issue changed.
//
// This is a "dual write": the DB commit already happened, so if the publish
// fails the request still succeeds and the search index silently misses the
// change. We log and count it so the loss is at least visible.
func (s *Issues) publish(ctx context.Context, i domain.Issue) {
	err := s.pub.Publish(ctx, domain.IssueEvent{
		Type:       "issue.upserted",
		IssueID:    i.ID,
		Version:    i.Version,
		OccurredAt: time.Now().UTC(),
		RequestID:  reqctx.RequestID(ctx),
	})
	if err != nil {
		metrics.EventsPublished.WithLabelValues("error").Inc()
		s.log.ErrorContext(ctx, "event publish failed; search index will miss this change",
			"issue_id", i.ID, "version", i.Version, "err", err)
		return
	}
	metrics.EventsPublished.WithLabelValues("ok").Inc()
}
