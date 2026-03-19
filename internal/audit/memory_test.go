package audit

import (
	"context"
	"testing"
	"time"
)

func TestMemorySinkListByProviderSortedDesc(t *testing.T) {
	sink := NewMemorySink()

	first := time.Date(2026, 3, 14, 10, 0, 0, 0, time.UTC)
	second := first.Add(time.Minute)
	if err := sink.Append(context.Background(), Event{
		Type:       EventProviderRegistered,
		ProviderID: "prov_a",
		CreatedAt:  first,
	}); err != nil {
		t.Fatalf("append first event: %v", err)
	}
	if err := sink.Append(context.Background(), Event{
		Type:       EventManifestPublished,
		ProviderID: "prov_a",
		CreatedAt:  second,
	}); err != nil {
		t.Fatalf("append second event: %v", err)
	}
	if err := sink.Append(context.Background(), Event{
		Type:       EventProviderRegistered,
		ProviderID: "prov_b",
		CreatedAt:  second,
	}); err != nil {
		t.Fatalf("append unrelated event: %v", err)
	}

	events := sink.ListByProvider("prov_a")
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if events[0].Type != EventManifestPublished {
		t.Fatalf("expected latest event first, got %q", events[0].Type)
	}
}
