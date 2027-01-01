// Package store is the only code that talks SQL. Everything above it works
// with domain types.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	_ "github.com/go-sql-driver/mysql" // registers the "mysql" driver
)

type Store struct {
	db *sql.DB
}

// Open creates the connection pool. sql.DB is a pool, not one connection:
// each query borrows a connection and returns it when done.
func Open(dsn string, maxOpen int) (*Store, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxOpen) // hard cap; goroutine number maxOpen+1 waits
	db.SetMaxIdleConns(maxOpen) // keep warm connections around
	db.SetConnMaxLifetime(5 * time.Minute)
	return &Store{db: db}, nil
}

func (s *Store) DB() *sql.DB                    { return s.db }
func (s *Store) Close() error                   { return s.db.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) UserByToken(ctx context.Context, token string) (reqctx.User, error) {
	var u reqctx.User
	err := s.db.QueryRowContext(ctx, `SELECT id, login FROM users WHERE api_token = ?`, token).Scan(&u.ID, &u.Login)
	if errors.Is(err, sql.ErrNoRows) {
		return u, domain.ErrNotFound
	}
	return u, err
}

func (s *Store) UserIDByLogin(ctx context.Context, login string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE login = ?`, login).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, domain.ErrNotFound
	}
	return id, err
}

const issueColumns = `i.id, i.title, i.description, i.status, i.priority, i.component,
	r.login, COALESCE(a.login, ''), i.version, i.created_at, i.updated_at`

const issueFrom = ` FROM issues i
	JOIN users r ON r.id = i.reporter_id
	LEFT JOIN users a ON a.id = i.assignee_id`

type scanner interface{ Scan(...any) error }

func scanIssue(row scanner) (domain.Issue, error) {
	var i domain.Issue
	err := row.Scan(&i.ID, &i.Title, &i.Description, &i.Status, &i.Priority, &i.Component,
		&i.Reporter, &i.Assignee, &i.Version, &i.CreatedAt, &i.UpdatedAt)
	return i, err
}

func (s *Store) CreateIssue(ctx context.Context, n domain.NewIssue, reporterID int64, assigneeID *int64) (domain.Issue, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO issues
		(title, description, status, priority, component, reporter_id, assignee_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		n.Title, n.Description, domain.StatusOpen, n.Priority, n.Component, reporterID, assigneeID)
	if err != nil {
		return domain.Issue{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.Issue{}, err
	}
	return s.GetIssue(ctx, id)
}

func (s *Store) GetIssue(ctx context.Context, id int64) (domain.Issue, error) {
	i, err := scanIssue(s.db.QueryRowContext(ctx, `SELECT `+issueColumns+issueFrom+` WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return i, domain.ErrNotFound
	}
	return i, err
}

// SaveIssue writes an updated issue only if nobody changed it since it was read
// (optimistic locking): the WHERE clause matches the version we started from.
func (s *Store) SaveIssue(ctx context.Context, i domain.Issue, expectedVersion int64, assigneeID *int64) (domain.Issue, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE issues SET
		title = ?, description = ?, status = ?, priority = ?, component = ?, assignee_id = ?,
		version = version + 1, updated_at = CURRENT_TIMESTAMP(6)
		WHERE id = ? AND version = ?`,
		i.Title, i.Description, i.Status, i.Priority, i.Component, assigneeID, i.ID, expectedVersion)
	if err != nil {
		return i, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return i, err
	}
	if n == 0 {
		return i, domain.ErrVersionConflict
	}
	return s.GetIssue(ctx, i.ID)
}

type ListFilter struct {
	Status    string
	Priority  string
	Component string
	Assignee  string
	Offset    int
	Limit     int
}

// ListIssues pages with LIMIT/OFFSET and counts the total. Both get slower
// as the table grows: OFFSET reads and throws away every skipped row.
func (s *Store) ListIssues(ctx context.Context, f ListFilter) ([]domain.Issue, int, error) {
	var where []string
	var args []any
	add := func(cond string, v string) {
		if v != "" {
			where = append(where, cond)
			args = append(args, v)
		}
	}
	add("i.status = ?", f.Status)
	add("i.priority = ?", f.Priority)
	add("i.component = ?", f.Component)
	add("a.login = ?", f.Assignee)
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*)`+issueFrom+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count issues: %w", err)
	}

	q := `SELECT ` + issueColumns + issueFrom + clause + ` ORDER BY i.updated_at DESC, i.id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, q, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("list issues: %w", err)
	}
	defer rows.Close()
	issues := []domain.Issue{}
	for rows.Next() {
		i, err := scanIssue(rows)
		if err != nil {
			return nil, 0, err
		}
		issues = append(issues, i)
	}
	return issues, total, rows.Err()
}

// IssuesAfter returns up to limit issues with id > afterID, in id order.
// The indexer's backfill uses it to walk the whole table in batches.
func (s *Store) IssuesAfter(ctx context.Context, afterID int64, limit int) ([]domain.Issue, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+issueColumns+issueFrom+` WHERE i.id > ? ORDER BY i.id LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Issue
	for rows.Next() {
		i, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) AddComment(ctx context.Context, issueID, authorID int64, body string) (domain.Comment, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO comments (issue_id, author_id, body) VALUES (?, ?, ?)`, issueID, authorID, body)
	if err != nil {
		return domain.Comment{}, err
	}
	id, _ := res.LastInsertId()
	var c domain.Comment
	err = s.db.QueryRowContext(ctx, `SELECT c.id, c.issue_id, u.login, c.body, c.created_at
		FROM comments c JOIN users u ON u.id = c.author_id WHERE c.id = ?`, id).
		Scan(&c.ID, &c.IssueID, &c.Author, &c.Body, &c.CreatedAt)
	return c, err
}

func (s *Store) ListComments(ctx context.Context, issueID int64) ([]domain.Comment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.issue_id, u.login, c.body, c.created_at
		FROM comments c JOIN users u ON u.id = c.author_id
		WHERE c.issue_id = ? ORDER BY c.id`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Comment{}
	for rows.Next() {
		var c domain.Comment
		if err := rows.Scan(&c.ID, &c.IssueID, &c.Author, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
