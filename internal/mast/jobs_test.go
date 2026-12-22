package mast

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/tick"
)

// Replicas share the jobs: each occurrence runs once, whoever takes it.
func TestReplicasShareJobs(t *testing.T) {
	url := os.Getenv("MAST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MAST_TEST_DATABASE_URL is not set")
	}
	db, err := cask.Open("pgx", cask.PoolConfig{URL: url}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	box, err := outbox.New(db.Pool(), outbox.Config{Table: outboxTable, Dialect: outbox.Postgres})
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
		Name: fmt.Sprintf("test-%d", time.Now().UnixNano()), Schedule: tick.Every(200 * time.Millisecond), Timeout: time.Second,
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
