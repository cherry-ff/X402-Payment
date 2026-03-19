package audit

import (
	"context"
	"sort"
	"sync"
)

// MemorySink is the dev-only synchronous in-memory audit implementation.
type MemorySink struct {
	mu     sync.RWMutex
	events []Event
	nextID int64
}

func NewMemorySink() *MemorySink {
	return &MemorySink{}
}

func (s *MemorySink) Append(_ context.Context, event Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.nextID++
	if event.EventID == 0 {
		event.EventID = s.nextID
	}
	s.events = append(s.events, event)
	return nil
}

func (s *MemorySink) ListByProvider(providerID string) []Event {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]Event, 0)
	for _, event := range s.events {
		if event.ProviderID == providerID {
			items = append(items, event)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].EventID > items[j].EventID
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	return items
}
