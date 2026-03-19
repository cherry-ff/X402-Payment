package audit

import (
	"context"
	"database/sql"
)

// MySQLSink is the Phase 1 synchronous audit implementation.
type MySQLSink struct {
	db *sql.DB
}

func NewMySQLSink(db *sql.DB) *MySQLSink {
	return &MySQLSink{db: db}
}

func (s *MySQLSink) Append(ctx context.Context, event Event) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_events (
			provider_id,
			interface_id,
			payment_id,
			event_type,
			payload,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?)
	`,
		event.ProviderID,
		event.InterfaceID,
		event.PaymentID,
		event.Type,
		event.Payload,
		event.CreatedAt,
	)
	return err
}
