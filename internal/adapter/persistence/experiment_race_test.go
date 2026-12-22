//go:build integration

package persistence_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	"github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/testkit/memory"
)

func running(t *testing.T, svc *appexp.Service) string {
	t.Helper()
	exp, err := svc.Create(t.Context(), experiments.Experiment{
		AppID: app, Env: "prod", Name: "checkout", FlagKey: "checkout", ControlVariant: "a",
		ExpectedWeights: []experiments.VariantWeight{{Variant: "a", Weight: 50}, {Variant: "b", Weight: 50}},
		PrimaryMetric:   experiments.MetricDefinition{Name: "paid", EventName: "paid", Kind: experiments.MetricConversion},
	}, appexp.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Start(t.Context(), app, "prod", exp.ID, appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	return exp.ID
}

// A pause that read the experiment before another replica concluded it does
// not undo the conclusion.
func TestPauseDoesNotUndoConclusion(t *testing.T) {
	db := open(t)
	store, reader := persistence.NewExperimentStore(db), persistence.NewEventStore(db)
	one := appexp.New(store, reader, nil, nil, memory.IDs("exp"))
	other := appexp.New(store, reader, nil, nil, memory.IDs("exp"))
	id := running(t, one)

	concluded := make(chan error, 1)
	var asked atomic.Bool
	// The pause asks for the time once it has read the experiment.
	one.SetClock(func() time.Time {
		if !asked.Swap(true) {
			go func() {
				_, err := other.Conclude(t.Context(), app, "prod", id, "b", "b sells more", appexp.Actor{})
				concluded <- err
			}()
			select {
			case err := <-concluded:
				concluded <- err
			case <-time.After(500 * time.Millisecond): // it waits for the pause
			}
		}
		return time.Now()
	})
	if _, err := one.Pause(t.Context(), app, "prod", id, appexp.Actor{}); err != nil {
		t.Errorf("Pause = %v", err)
	}
	if err := <-concluded; err != nil {
		t.Fatalf("Conclude = %v", err)
	}
	if exp, err := one.Get(t.Context(), app, "prod", id); err != nil || exp.State != experiments.StateConcluded || exp.WinningVariant != "b" || exp.EndedAt.IsZero() {
		t.Errorf("after both the experiment is %s with winner %q, %v; want it concluded", exp.State, exp.WinningVariant, err)
	}
}

// Of conclusions at the same time one holds, and the others are told so.
func TestExperimentIsConcludedOnce(t *testing.T) {
	db := open(t)
	svc := appexp.New(persistence.NewExperimentStore(db), persistence.NewEventStore(db), nil, nil, memory.IDs("exp"))
	id := running(t, svc)
	var done atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := svc.Conclude(t.Context(), app, "prod", id, "b", "", appexp.Actor{})
			if err == nil {
				done.Add(1)
			} else if code, _ := errs.Code.From(err); code != fault.CodeConflict {
				t.Errorf("Conclude = %v, want a conflict", err)
			}
		})
	}
	wg.Wait()
	if n := done.Load(); n != 1 {
		t.Errorf("concluded %d times, want once", n)
	}
}
