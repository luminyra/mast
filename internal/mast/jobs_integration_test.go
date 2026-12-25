//go:build integration

package mast

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/tick"
)

// Replicas share the jobs: each occurrence runs once, whoever takes it.
func TestReplicasShareJobs(t *testing.T) {
	db := casktest.Open(t, "MAST_TEST_DATABASE_URL", nil)
	box, err := outbox.New(db.Pool(), outbox.Config{Table: persistence.OutboxTable, Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range box.Schema() {
		if _, err := db.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	runs := map[time.Time]int{}
	job := tick.Job{
		Name: "test", Schedule: tick.Every(200 * time.Millisecond), Timeout: time.Second,
		Run: func(ctx context.Context) error {
			at, _ := tick.Scheduled(ctx)
			mu.Lock()
			defer mu.Unlock()
			runs[at]++
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var replicas sync.WaitGroup
	for range 3 {
		replicas.Go(func() { _ = newScheduler(box, slog.New(slog.DiscardHandler), []tick.Job{job}).Run(ctx) })
	}
	replicas.Wait()
	if len(runs) < 5 {
		t.Fatalf("ran %d times in two seconds", len(runs))
	}
	for at, n := range runs {
		if n != 1 {
			t.Errorf("the run of %s ran %d times", at, n)
		}
	}
}
