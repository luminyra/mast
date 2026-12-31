//go:build integration

package persistence_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/adapter/persistence"
	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// A rollback and a kill switch at the same time, on two replicas, leave the
// flag killed whichever comes first.
func TestKillDuringRollback(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	replicas := [2]*appflags.Service{}
	for i := range replicas {
		replicas[i] = appflags.New(persistence.NewFlagStore(db), nil, nil, nil)
	}
	first := map[string]int{}
	for i := range 40 {
		env := fmt.Sprintf("env%d", i)
		for v, doc := range []string{`{"flags":{"pay":{"default":"on"}}}`, `{"flags":{"pay":{"default":"off"}}}`} {
			if _, err := replicas[0].PublishRelease(ctx, app, env, appflags.Publication{DocumentJSON: doc, BaseVersion: int64(v)}, appflags.Actor{}); err != nil {
				t.Fatal(err)
			}
		}
		ready := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-ready
			if _, err := replicas[0].RollbackRelease(ctx, app, env, 1, 0, 0, "", appflags.Actor{}); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			<-ready
			if _, err := replicas[1].KillFlag(ctx, app, env, "pay", true, "", appflags.Actor{}); err != nil {
				t.Error(err)
			}
		})
		close(ready)
		wg.Wait()
		rel, err := replicas[0].GetRelease(ctx, app, env, 0)
		if err != nil || rel.Version != 4 {
			t.Fatalf("latest = v%d, %v, want v4", rel.Version, err)
		}
		first[rel.Comment]++
		if f := rel.Document.Flags["pay"]; !f.Killed || f.Default != "on" {
			t.Errorf("%s last: live = %s, want v1 with pay killed", rel.Comment, rel.RawJSON)
		}
	}
	t.Logf("last came: %v", first)
}

// A rollback that waits for a kill switch under way sees it.
func TestRollbackWaitsForKill(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewFlagStore(db)
	svc := appflags.New(store, nil, nil, nil)
	if _, err := svc.PublishRelease(ctx, app, "prod", appflags.Publication{DocumentJSON: `{"flags":{"pay":{"default":"on"}}}`}, appflags.Actor{}); err != nil {
		t.Fatal(err)
	}
	rolledBack := make(chan error, 1)
	// The transaction of the kill switch ends only once the rollback is
	// waiting for its lock.
	if err := store.Tx(ctx, app, "prod", func(tx context.Context) error {
		go func() {
			_, err := svc.RollbackRelease(ctx, app, "prod", 1, 0, 0, "", appflags.Actor{})
			rolledBack <- err
		}()
		if !waitsForLock(ctx, t, db, rolledBack) {
			t.Error("the rollback did not wait")
		}
		_, err := svc.KillFlag(tx, app, "prod", "pay", true, "", appflags.Actor{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-rolledBack; err != nil {
		t.Fatal(err)
	}
	if rel, err := svc.GetRelease(ctx, app, "prod", 0); err != nil || rel.Version != 3 || !rel.Document.Flags["pay"].Killed {
		t.Errorf("live = v%d %s, %v, want v3 with pay killed", rel.Version, rel.RawJSON, err)
	}
}

// A flag that was removed is as it last was in the releases of its own
// environment.
func TestKilledWhenLastReleased(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewFlagStore(db)
	for env, docs := range map[string][]string{
		"prod": {
			`{"flags":{"killed":{"default":"on"},"restored":{"default":"on","killed":true},"live":{"default":"on"}}}`,
			`{"flags":{"killed":{"default":"on","killed":true},"restored":{"default":"on"}}}`,
			`{"flags":{}}`,
		},
		"dev": {`{"flags":{"live":{"default":"on","killed":true}}}`},
	} {
		for i, doc := range docs {
			if err := store.CreateRelease(ctx, domain.Release{AppID: app, Env: env, Version: int64(i + 1), RawJSON: doc, PublishedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := store.KilledWhenLastReleased(ctx, app, "prod", []string{"killed", "restored", "live", "new"})
	if err != nil || !slices.Equal(got, []string{"killed"}) {
		t.Errorf("KilledWhenLastReleased = %v, %v, want killed alone", got, err)
	}
}

// Whether an instance hears of kills beside a release is what it said last.
func TestInstanceTakesKills(t *testing.T) {
	store := persistence.NewFlagStore(open(t))
	st := domain.InstanceStatus{AppID: app, Env: "prod", InstanceID: "a", SDKVersion: "mast-go/0.1.0", LastSeenAt: time.Now()}
	for _, st.TakesKills = range []bool{true, false, true} {
		if err := store.UpsertInstance(t.Context(), st); err != nil {
			t.Fatal(err)
		}
		if got, err := store.ListInstances(t.Context(), app, "prod", time.Time{}); err != nil || len(got) != 1 || got[0].TakesKills != st.TakesKills {
			t.Errorf("instances = %+v, %v, want takes kills = %v", got, err, st.TakesKills)
		}
	}
}
