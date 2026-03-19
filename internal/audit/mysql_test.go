package audit

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestMySQLSinkAppend(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	sink := NewMySQLSink(db)
	event := Event{
		Type:        EventChallengeIssued,
		ProviderID:  "prov_1",
		InterfaceID: "weather.v1.current",
		PaymentID:   "pay_1",
		Payload:     `{"ok":true}`,
		CreatedAt:   time.Now().UTC(),
	}

	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO audit_events (
			provider_id,
			interface_id,
			payment_id,
			event_type,
			payload,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?)
	`)).
		WithArgs(
			event.ProviderID,
			event.InterfaceID,
			event.PaymentID,
			event.Type,
			event.Payload,
			event.CreatedAt,
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := sink.Append(t.Context(), event); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}
