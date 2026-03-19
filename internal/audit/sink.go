package audit

import "context"

// AuditSink is the narrow seam that can later fan out to Kafka or another async bus.
type AuditSink interface {
	Append(ctx context.Context, event Event) error
}
