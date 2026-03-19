package main

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/captain/x402-payment/internal/ledger"
	"github.com/captain/x402-payment/internal/reconcile"
)

func startPendingReservationCleanupLoop(ctx context.Context, service *reconcile.Service, interval time.Duration, batchSize int) {
	if service == nil || interval <= 0 || batchSize <= 0 {
		return
	}

	go func() {
		runPendingReservationCleanupPass(ctx, service, batchSize)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runPendingReservationCleanupPass(ctx, service, batchSize)
			}
		}
	}()
}

func runPendingReservationCleanupPass(ctx context.Context, service *reconcile.Service, batchSize int) {
	cutoff := time.Now().UTC().Add(-ledger.PendingReservationLease)
	items, err := service.ExpirePending(ctx, cutoff, batchSize)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		log.Printf("pending reservation cleanup failed: %v", err)
		return
	}
	if len(items) == 0 {
		return
	}
	log.Printf("pending reservation cleanup expired=%d cutoff=%s", len(items), cutoff.Format(time.RFC3339))
}
