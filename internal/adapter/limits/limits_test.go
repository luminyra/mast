package limits

import (
	"context"
	"testing"
	"time"

	"github.com/luminyra/resil"
)

type countingStore struct {
	resil.CounterStore
	adds int
}

func (s *countingStore) Add(ctx context.Context, key string, n int64, ttl time.Duration) (int64, error) {
	s.adds++
	return s.CounterStore.Add(ctx, key, n, ttl)
}

// A batch of events is booked in a few calls to the store, and the limit
// holds to the event.
func TestAllowBooksInBatches(t *testing.T) {
	store := &countingStore{CounterStore: resil.NewMemoryCounterStore()}
	l, err := New(store, 10000, time.Hour, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if ok, err := l.Allow(t.Context(), "app", 500); !ok || err != nil {
			t.Fatalf("batch %d = %v, %v", i, ok, err)
		}
	}
	if store.adds != 100 {
		t.Errorf("10,000 events took %d calls to the store, want 100", store.adds)
	}
	if ok, _ := l.Allow(t.Context(), "app", 1); ok {
		t.Error("the limit let one more through")
	}
}
