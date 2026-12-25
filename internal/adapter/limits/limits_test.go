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
	l, err := New(store, Config{App: 10000, Window: time.Hour}, func(err error) { t.Error(err) })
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
	if ok, _ := l.AllowClient(t.Context(), "app", 20000); !ok {
		t.Error("a client is limited without a limit")
	}
}

// Each client has a limit of its own, apart from the app's.
func TestClientsAreLimitedOneByOne(t *testing.T) {
	l, err := New(resil.NewMemoryCounterStore(), Config{Client: 500, Window: time.Hour}, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		key  string
		n    int
		want bool
	}{{"ann", 500, true}, {"ann", 1, false}, {"bob", 500, true}} {
		if ok, err := l.AllowClient(t.Context(), step.key, step.n); ok != step.want || err != nil {
			t.Errorf("%d of %s = %v, %v, want %v", step.n, step.key, ok, err, step.want)
		}
	}
	if ok, _ := l.Allow(t.Context(), "ann", 20000); !ok {
		t.Error("the app is limited without a limit")
	}
}
