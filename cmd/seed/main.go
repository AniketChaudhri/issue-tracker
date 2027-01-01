// Command seed creates demo users and fake issues/comments.
//
//	seed                      # users only (idempotent)
//	seed -issues 200          # users + 200 issues
//	seed -issues 2000000      # a "big" database for performance work
//
// Issues are inserted directly into the DB, so no events are published:
// run `indexer -reindex` afterwards to make them searchable.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/config"
	_ "github.com/go-sql-driver/mysql"
)

// Demo users. The token is the password for the API: "Bearer dev-alice".
var users = []string{"alice", "bob", "carol", "dave", "erin", "scriptbot"}

var (
	components = []string{"editor", "search", "auth", "billing", "api", "notifications", "reports", "mobile", "importer", "admin"}
	statuses   = []string{"open", "open", "open", "in_progress", "resolved", "closed", "closed"}
	priorities = []string{"p0", "p1", "p1", "p2", "p2", "p2", "p3", "p3"}
	verbs      = []string{"Crash", "Slow response", "Wrong result", "Timeout", "Memory leak", "Broken layout", "Missing data", "Duplicate entries", "Login loop", "Export fails"}
	places     = []string{"when saving", "on the dashboard", "during import", "after upgrade", "in dark mode", "for large files", "on first load", "with special characters", "under load", "on mobile"}
	words      = strings.Fields("the user reports that after clicking the button nothing happens and the page keeps loading until a timeout error appears in the console with a stack trace pointing at the request handler retrying did not help clearing cache did not help it happens every time on production but not on staging")
)

func main() {
	nIssues := flag.Int("issues", 0, "number of issues to create")
	commentsPer := flag.Int("comments", 2, "average comments per issue")
	batch := flag.Int("batch", 1000, "rows per INSERT statement")
	ifEmpty := flag.Bool("if-empty", false, "only create issues if the issues table is empty")
	flag.Parse()

	db, err := sql.Open("mysql", config.Load().DBDSN)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	for _, u := range users {
		if _, err := db.Exec(`INSERT IGNORE INTO users (login, display_name, api_token) VALUES (?, ?, ?)`,
			u, strings.ToUpper(u[:1])+u[1:], "dev-"+u); err != nil {
			log.Fatalf("create user %s: %v", u, err)
		}
	}
	var userIDs []int64
	rows, err := db.Query(`SELECT id FROM users`)
	if err != nil {
		log.Fatal(err)
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		userIDs = append(userIDs, id)
	}
	rows.Close()
	log.Printf("users ready: %v", users)

	if *ifEmpty {
		var existing int
		if err := db.QueryRow(`SELECT COUNT(*) FROM issues`).Scan(&existing); err != nil {
			log.Fatal(err)
		}
		if existing > 0 {
			log.Printf("issues table has %d rows; skipping (-if-empty)", existing)
			return
		}
	}

	start := time.Now()
	for done := 0; done < *nIssues; {
		n := min(*batch, *nIssues-done)
		firstID, err := insertIssues(db, n, userIDs)
		if err != nil {
			log.Fatal(err)
		}
		if err := insertComments(db, firstID, n, *commentsPer, userIDs); err != nil {
			log.Fatal(err)
		}
		done += n
		if done%50000 == 0 || done == *nIssues {
			log.Printf("issues: %d/%d (%.0f/s)", done, *nIssues, float64(done)/time.Since(start).Seconds())
		}
	}
}

// insertIssues writes n issues in one multi-row INSERT and returns the first new ID.
func insertIssues(db *sql.DB, n int, userIDs []int64) (int64, error) {
	var sb strings.Builder
	sb.WriteString(`INSERT INTO issues (title, description, status, priority, component, reporter_id, assignee_id, version, created_at, updated_at) VALUES `)
	args := make([]any, 0, n*10)
	now := time.Now()
	for i := range n {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("(?,?,?,?,?,?,?,?,?,?)")
		created := now.Add(-time.Duration(rand.Int64N(int64(3 * 365 * 24 * time.Hour))))
		updated := created.Add(time.Duration(rand.Int64N(int64(now.Sub(created)) + 1)))
		var assignee any
		if rand.IntN(4) > 0 { // 75% assigned
			assignee = pick(userIDs)
		}
		args = append(args,
			fmt.Sprintf("%s %s", pick(verbs), pick(places)),
			sentence(20+rand.IntN(60)),
			pick(statuses), pick(priorities), pick(components),
			pick(userIDs), assignee, 1+rand.IntN(5), created, updated)
	}
	res, err := db.Exec(sb.String(), args...)
	if err != nil {
		return 0, fmt.Errorf("insert issues: %w", err)
	}
	// For a multi-row INSERT, MariaDB returns the ID of the first row, and
	// InnoDB assigns the batch consecutive IDs.
	return res.LastInsertId()
}

func insertComments(db *sql.DB, firstID int64, n, avg int, userIDs []int64) error {
	if avg <= 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString(`INSERT INTO comments (issue_id, author_id, body) VALUES `)
	var args []any
	count := 0
	for i := range n {
		for range rand.IntN(2*avg + 1) {
			if count > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("(?,?,?)")
			args = append(args, firstID+int64(i), pick(userIDs), sentence(5+rand.IntN(30)))
			count++
		}
	}
	if count == 0 {
		return nil
	}
	_, err := db.Exec(sb.String(), args...)
	return err
}

func pick[T any](xs []T) T { return xs[rand.IntN(len(xs))] }

func sentence(n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = pick(words)
	}
	return strings.Join(out, " ")
}
