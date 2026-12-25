package limits

import (
	"context"
	"testing"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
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
	l, err := New(store, Config{Backend: 10000, Window: time.Hour}, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if ok, err := l.Allow(t.Context(), appevents.LimitBackend, "app", 500); !ok || err != nil {
			t.Fatalf("batch %d = %v, %v", i, ok, err)
		}
	}
	if store.adds != 100 {
		t.Errorf("10,000 events took %d calls to the store, want 100", store.adds)
	}
	if ok, _ := l.Allow(t.Context(), appevents.LimitBackend, "app", 1); ok {
		t.Error("the limit let one more through")
	}
	if ok, _ := l.Allow(t.Context(), appevents.LimitClient, "app", 20000); !ok {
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
		if ok, err := l.Allow(t.Context(), appevents.LimitClient, step.key, step.n); ok != step.want || err != nil {
			t.Errorf("%d of %s = %v, %v, want %v", step.n, step.key, ok, err, step.want)
		}
	}
	if ok, _ := l.Allow(t.Context(), appevents.LimitBackend, "ann", 20000); !ok {
		t.Error("the app is limited without a limit")
	}
}

// What one kind of sender uses up, the others still have, each to its own
// limit.
func TestTotalsAreApart(t *testing.T) {
	l, err := New(resil.NewMemoryCounterStore(), Config{Backend: 700, Users: 600, Visitors: 500, Window: time.Hour}, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		limit appevents.Limit
		n     int
	}{{appevents.LimitVisitors, 500}, {appevents.LimitUsers, 600}, {appevents.LimitBackend, 700}} {
		if ok, err := l.Allow(t.Context(), step.limit, "app", step.n); !ok || err != nil {
			t.Errorf("%d of %s = %v, %v, want them taken", step.n, step.limit, ok, err)
		}
		if ok, _ := l.Allow(t.Context(), step.limit, "app", 1); ok {
			t.Errorf("one more of %s is taken", step.limit)
		}
	}
}
