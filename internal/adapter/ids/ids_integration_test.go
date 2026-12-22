//go:build integration

package ids

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
)

func open(t testing.TB) *cask.DB {
	return casktest.Open(t, "MAST_TEST_DATABASE_URL", migrations.FS)
}

func newNode(db *cask.DB) *Node {
	return &Node{DB: db, ID: 3, TTL: 3 * time.Second, Logger: slog.New(slog.DiscardHandler)}
}

func TestNode(t *testing.T) {
	db, ctx := open(t), t.Context()
	first := newNode(db)
	gen, err := New(ctx, first, "ev_")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gen.Next(); !errors.Is(err, ErrNotHeld) {
		t.Errorf("Next before Claim = %v", err)
	}
	if err := first.Claim(ctx); err != nil {
		t.Fatal(err)
	}
	running, crash := context.WithCancel(ctx)
	ended := make(chan error, 1)
	go func() { ended <- first.Run(running) }()

	// One that runs keeps its ID, for longer than TTL.
	if err := newNode(db).Claim(ctx); err == nil || !strings.Contains(err.Error(), "node_id 3 is in use") {
		t.Fatalf("a second Claim = %v, want it refused", err)
	}
	time.Sleep(first.TTL)
	if id, err := gen.Next(); err != nil || !strings.HasPrefix(id, "ev_") {
		t.Errorf("Next = %q, %v", id, err)
	}

	// One that crashed gives it up after TTL, and makes no more IDs.
	crash()
	if err := <-ended; err != nil {
		t.Errorf("Run = %v", err)
	}
	second, began := newNode(db), time.Now()
	if err := second.Claim(ctx); err != nil || time.Since(began) > second.TTL+time.Second {
		t.Fatalf("Claim after a crash = %v in %s", err, time.Since(began))
	}
	if _, err := gen.Next(); !errors.Is(err, ErrNotHeld) {
		t.Errorf("Next of the crashed one = %v", err)
	}
	// Were it only cut off from the database, it finds out and leaves the row.
	if err := first.Run(ctx); err == nil || !strings.Contains(err.Error(), "taken by another replica") {
		t.Errorf("Run of the one that lost its ID = %v", err)
	}
	if err := first.Release(ctx); err != nil {
		t.Error(err)
	}

	// One that stops gives it back at once.
	if err := second.Release(ctx); err != nil {
		t.Fatal(err)
	}
	began = time.Now()
	if err := newNode(db).Claim(ctx); err != nil || time.Since(began) > time.Second {
		t.Errorf("Claim after Release = %v in %s", err, time.Since(began))
	}
}

func BenchmarkNext(b *testing.B) {
	node := newNode(open(b))
	node.TTL = time.Hour
	if err := node.Claim(b.Context()); err != nil {
		b.Fatal(err)
	}
	gen, err := New(b.Context(), node, "ev_")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := gen.Next(); err != nil {
			b.Fatal(err)
		}
	}
}
