package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/captain/x402-payment/internal/config"
	"github.com/captain/x402-payment/internal/ledger"
	appmigrations "github.com/captain/x402-payment/migrations"
	_ "github.com/go-sql-driver/mysql"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if cfg.MySQLDSN == "" {
		log.Fatalf("MYSQL_DSN is required for resultgc")
	}

	fs := flag.NewFlagSet("resultgc", flag.ExitOnError)
	before := fs.String("before", time.Now().UTC().Format(time.RFC3339), "purge entries with retain_until <= this RFC3339 timestamp")
	limit := fs.Int("limit", 500, "maximum number of cached results to delete")
	fs.Parse(os.Args[1:])

	beforeTime, err := time.Parse(time.RFC3339, *before)
	if err != nil {
		log.Fatalf("parse before: %v", err)
	}

	db, err := sql.Open("mysql", cfg.MySQLDSN)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()

	if err := db.PingContext(context.Background()); err != nil {
		log.Fatalf("ping mysql: %v", err)
	}
	if err := appmigrations.Apply(context.Background(), db); err != nil {
		log.Fatalf("apply mysql migrations: %v", err)
	}

	store := ledger.NewMySQLStore(db)
	removed, err := store.PurgeExpiredPaymentResults(context.Background(), beforeTime.UTC(), *limit)
	if err != nil {
		log.Fatalf("purge expired payment results: %v", err)
	}
	fmt.Printf("purged=%d before=%s\n", removed, beforeTime.UTC().Format(time.RFC3339))
}
