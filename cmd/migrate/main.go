// Command migrate applies schema migrations (migrations/*.sql) with goose.
// It runs once before the API starts; goose records applied versions in the
// goose_db_version table, so running it again is safe.
package main

import (
	"context"
	"database/sql"
	"flag"
	"log"

	"github.com/AniketChaudhri/issue-tracker/internal/config"
	"github.com/AniketChaudhri/issue-tracker/migrations"
	_ "github.com/go-sql-driver/mysql"
	"github.com/pressly/goose/v3"
)

func main() {
	cmd := flag.String("cmd", "up", "goose command: up, down, status, version")
	flag.Parse()

	db, err := sql.Open("mysql", config.Load().DBDSN)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("mysql"); err != nil {
		log.Fatal(err)
	}
	if err := goose.RunContext(context.Background(), *cmd, db, "."); err != nil {
		log.Fatalf("migrate %s: %v", *cmd, err)
	}
}
