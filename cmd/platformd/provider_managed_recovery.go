package main

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/captain/x402-payment/internal/gateway"
	"github.com/captain/x402-payment/internal/reconcile"
)

type providerManagedRecoverySnapshot struct {
	Enabled           bool       `json:"enabled"`
	IntervalSeconds   int        `json:"interval_seconds"`
	BatchSize         int        `json:"batch_size"`
	LastRunStartedAt  *time.Time `json:"last_run_started_at,omitempty"`
	LastRunFinishedAt *time.Time `json:"last_run_finished_at,omitempty"`
	LastRunScanned    int        `json:"last_run_scanned"`
	LastRunSucceeded  int        `json:"last_run_succeeded"`
	LastRunFailed     int        `json:"last_run_failed"`
	LastRunPending    int        `json:"last_run_pending"`
	LastRunSkipped    int        `json:"last_run_skipped"`
	LastRunErrored    int        `json:"last_run_errored"`
	TotalRuns         int        `json:"total_runs"`
	TotalSucceeded    int        `json:"total_succeeded"`
	TotalFailed       int        `json:"total_failed"`
	TotalPending      int        `json:"total_pending"`
	TotalSkipped      int        `json:"total_skipped"`
	TotalErrored      int        `json:"total_errored"`
	ConsecutiveErrors int        `json:"consecutive_errors"`
	LastError         string     `json:"last_error,omitempty"`
}

type providerManagedRecoveryMonitor struct {
	mu       sync.RWMutex
	snapshot providerManagedRecoverySnapshot
}

func newProviderManagedRecoveryMonitor(interval time.Duration, batchSize int) *providerManagedRecoveryMonitor {
	return &providerManagedRecoveryMonitor{
		snapshot: providerManagedRecoverySnapshot{
			Enabled:         interval > 0 && batchSize > 0,
			IntervalSeconds: int(interval / time.Second),
			BatchSize:       batchSize,
		},
	}
}

func (m *providerManagedRecoveryMonitor) Snapshot() any {
	if m == nil {
		return providerManagedRecoverySnapshot{}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot
}

func (m *providerManagedRecoveryMonitor) beginRun(startedAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.snapshot.LastRunStartedAt = cloneTime(startedAt)
	m.snapshot.LastRunFinishedAt = nil
	m.snapshot.LastRunScanned = 0
	m.snapshot.LastRunSucceeded = 0
	m.snapshot.LastRunFailed = 0
	m.snapshot.LastRunPending = 0
	m.snapshot.LastRunSkipped = 0
	m.snapshot.LastRunErrored = 0
}

func (m *providerManagedRecoveryMonitor) finishRun(finishedAt time.Time, scanned, succeeded, failed, pending, skipped, errored int, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.snapshot.LastRunFinishedAt = cloneTime(finishedAt)
	m.snapshot.LastRunScanned = scanned
	m.snapshot.LastRunSucceeded = succeeded
	m.snapshot.LastRunFailed = failed
	m.snapshot.LastRunPending = pending
	m.snapshot.LastRunSkipped = skipped
	m.snapshot.LastRunErrored = errored
	m.snapshot.TotalRuns++
	m.snapshot.TotalSucceeded += succeeded
	m.snapshot.TotalFailed += failed
	m.snapshot.TotalPending += pending
	m.snapshot.TotalSkipped += skipped
	m.snapshot.TotalErrored += errored
	if lastErr != "" {
		m.snapshot.LastError = lastErr
		m.snapshot.ConsecutiveErrors++
		return
	}
	m.snapshot.LastError = ""
	m.snapshot.ConsecutiveErrors = 0
}

func startProviderManagedRecoveryLoop(ctx context.Context, service *reconcile.Service, relay *gateway.Handler, interval time.Duration, batchSize int) *providerManagedRecoveryMonitor {
	monitor := newProviderManagedRecoveryMonitor(interval, batchSize)
	if service == nil || relay == nil || interval <= 0 || batchSize <= 0 {
		return monitor
	}

	go func() {
		runProviderManagedRecoveryPass(ctx, service, relay, batchSize, monitor)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runProviderManagedRecoveryPass(ctx, service, relay, batchSize, monitor)
			}
		}
	}()
	return monitor
}

func runProviderManagedRecoveryPass(ctx context.Context, service *reconcile.Service, relay *gateway.Handler, batchSize int, monitor *providerManagedRecoveryMonitor) {
	startedAt := time.Now().UTC()
	if monitor != nil {
		monitor.beginRun(startedAt)
	}

	items, err := service.ListProviderManagedPending(ctx, batchSize)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		if monitor != nil {
			monitor.finishRun(time.Now().UTC(), 0, 0, 0, 0, 0, 0, err.Error())
		}
		log.Printf("provider-managed recovery scan failed: %v", err)
		return
	}
	if len(items) == 0 {
		if monitor != nil {
			monitor.finishRun(time.Now().UTC(), 0, 0, 0, 0, 0, 0, "")
		}
		return
	}

	var succeeded, failed, pending, skipped, errored int
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		outcome, err := relay.RecoverProviderManagedResult(ctx, item)
		if err != nil {
			errored++
			log.Printf("provider-managed recovery failed for payment %s: %v", item.PaymentID, err)
			continue
		}
		if !outcome.Handled {
			skipped++
			continue
		}
		switch outcome.State {
		case "succeeded":
			succeeded++
		case "failed":
			failed++
		case "pending":
			pending++
		default:
			skipped++
		}
	}

	if monitor != nil {
		monitor.finishRun(time.Now().UTC(), len(items), succeeded, failed, pending, skipped, errored, "")
	}

	log.Printf(
		"provider-managed recovery pass: scanned=%d succeeded=%d failed=%d pending=%d skipped=%d errored=%d",
		len(items), succeeded, failed, pending, skipped, errored,
	)
}

func cloneTime(value time.Time) *time.Time {
	cloned := value
	return &cloned
}
