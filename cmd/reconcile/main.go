package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/reconcile"
	_ "github.com/go-sql-driver/mysql"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		log.Fatal("MYSQL_DSN is required")
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()

	if err := db.PingContext(context.Background()); err != nil {
		log.Fatalf("ping mysql: %v", err)
	}

	service := reconcile.NewService(db, audit.NewMySQLSink(db))

	switch os.Args[1] {
	case "list-unknown":
		runListUnknown(service, os.Args[2:])
	case "list-expired-pending":
		runListExpiredPending(service, os.Args[2:])
	case "expire-pending":
		runExpirePending(service, os.Args[2:])
	case "resolve":
		runResolve(service, os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}

func runListUnknown(service *reconcile.Service, args []string) {
	fs := flag.NewFlagSet("list-unknown", flag.ExitOnError)
	providerID := fs.String("provider-id", "", "filter by provider_id")
	fs.Parse(args)

	items, err := service.ListUnknown(context.Background(), *providerID)
	if err != nil {
		log.Fatalf("list unknown settlements: %v", err)
	}
	printJSON(items)
}

func runListExpiredPending(service *reconcile.Service, args []string) {
	fs := flag.NewFlagSet("list-expired-pending", flag.ExitOnError)
	providerID := fs.String("provider-id", "", "filter by provider_id")
	before := fs.String("before", time.Now().UTC().Add(-ledger.PendingReservationLease).Format(time.RFC3339), "list pending reservations with requested_at <= this RFC3339 timestamp")
	limit := fs.Int("limit", 100, "maximum number of pending reservations to list")
	fs.Parse(args)

	beforeTime, err := time.Parse(time.RFC3339, *before)
	if err != nil {
		log.Fatalf("parse before: %v", err)
	}
	items, err := service.ListExpiredPending(context.Background(), *providerID, beforeTime.UTC(), *limit)
	if err != nil {
		log.Fatalf("list expired pending reservations: %v", err)
	}
	printJSON(items)
}

func runExpirePending(service *reconcile.Service, args []string) {
	fs := flag.NewFlagSet("expire-pending", flag.ExitOnError)
	before := fs.String("before", time.Now().UTC().Add(-ledger.PendingReservationLease).Format(time.RFC3339), "expire pending reservations with requested_at <= this RFC3339 timestamp")
	limit := fs.Int("limit", 100, "maximum number of pending reservations to expire")
	fs.Parse(args)

	beforeTime, err := time.Parse(time.RFC3339, *before)
	if err != nil {
		log.Fatalf("parse before: %v", err)
	}
	items, err := service.ExpirePending(context.Background(), beforeTime.UTC(), *limit)
	if err != nil {
		log.Fatalf("expire pending reservations: %v", err)
	}
	printJSON(items)
}

func runResolve(service *reconcile.Service, args []string) {
	fs := flag.NewFlagSet("resolve", flag.ExitOnError)
	paymentID := fs.String("payment-id", "", "payment_id to reconcile")
	status := fs.String("status", "", "target status: settled or failed")
	txHash := fs.String("tx-hash", "", "chain tx hash when status=settled")
	errorDetail := fs.String("error-detail", "", "manual failure detail when status=failed")
	fs.Parse(args)

	if *paymentID == "" {
		log.Fatal("payment-id is required")
	}

	entry, err := service.Resolve(context.Background(), *paymentID, *status, *txHash, *errorDetail)
	if err != nil {
		log.Fatalf("resolve unknown settlement: %v", err)
	}
	printJSON(entry)
}

func printJSON(value any) {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		log.Fatalf("marshal json: %v", err)
	}
	fmt.Println(string(encoded))
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  reconcile list-unknown [-provider-id prov_123]")
	fmt.Fprintln(os.Stderr, "  reconcile list-expired-pending [-provider-id prov_123] [-before 2026-03-15T00:00:00Z] [-limit 100]")
	fmt.Fprintln(os.Stderr, "  reconcile expire-pending [-before 2026-03-15T00:00:00Z] [-limit 100]")
	fmt.Fprintln(os.Stderr, "  reconcile resolve -payment-id pay_123 -status settled -tx-hash 0xabc")
	fmt.Fprintln(os.Stderr, "  reconcile resolve -payment-id pay_123 -status failed [-error-detail note]")
}
