package persistence_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
)

// open returns PostgreSQL at MAST_TEST_DATABASE_URL, a database that tests
// may write to, or skips the test.
func open(t *testing.T) *cask.DB {
	t.Helper()
	url := os.Getenv("MAST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MAST_TEST_DATABASE_URL is not set")
	}
	db, err := cask.Open("pgx", cask.PoolConfig{URL: url}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(t.Context(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	return db
}

// A row that is not there is an answer, not an error: an environment starts
// with neither a release nor a draft.
func TestFirstReleaseOfAnEnvironment(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewFlagStore(db)
	app := fmt.Sprintf("test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.Exec(context.WithoutCancel(ctx), `DELETE FROM flag_releases WHERE app_id = @app`, cask.Args{"app": app})
	})
	svc := appflags.New(store, nil, nil, nil)
	if d, err := svc.GetDraft(ctx, app, "prod"); err != nil || d.BaseVersion != 0 {
		t.Fatalf("GetDraft = %+v, %v", d, err)
	}
	if rel, err := svc.PublishRelease(ctx, app, "prod", "first", `{"flags":{}}`, appflags.Actor{}); err != nil || rel.Version != 1 {
		t.Fatalf("PublishRelease = %+v, %v", rel, err)
	}
	if envs, err := store.ListEnvs(ctx, app); err != nil || !slices.Equal(envs, []string{"prod"}) {
		t.Errorf("ListEnvs = %v, %v", envs, err)
	}
	if _, ok, err := persistence.NewEventStore(db).GetSchema(ctx, app, "none"); ok || err != nil {
		t.Errorf("GetSchema = %v, %v", ok, err)
	}
	exps := persistence.NewExperimentStore(db)
	if _, ok, err := exps.GetExperiment(ctx, app, "prod", "none"); ok || err != nil {
		t.Errorf("GetExperiment = %v, %v", ok, err)
	}
	if _, ok, err := exps.GetResults(ctx, app, "prod", "none"); ok || err != nil {
		t.Errorf("GetResults = %v, %v", ok, err)
	}
}

// The rollup looks a few hours back at a time; a day's count must still
// hold the whole day.
func TestRollupKeepsTheWholeDay(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewEventStore(db)
	app := fmt.Sprintf("test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		for _, table := range []string{"events", "metric_rollups"} {
			_, _ = db.Exec(context.WithoutCancel(ctx), `DELETE FROM `+table+` WHERE app_id = @app`, cask.Args{"app": app})
		}
	})
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	var batch []events.Event
	for i, at := range []time.Duration{time.Hour, 9*time.Hour + 5*time.Minute, 9*time.Hour + 50*time.Minute, 11 * time.Hour} {
		batch = append(batch, events.Event{
			EventID: fmt.Sprintf("%s-%d", app, i), AppID: app, Env: "prod", Name: "signup", SubjectID: "u",
			OccurredAt: day.Add(at), ReceivedAt: day.Add(at),
		})
	}
	if _, _, err := store.InsertEvents(ctx, batch); err != nil {
		t.Fatal(err)
	}
	now := day.Add(11*time.Hour + 30*time.Minute)
	if _, err := store.RollupRange(ctx, now.Add(-2*time.Hour), now); err != nil {
		t.Fatal(err)
	}
	for g, want := range map[events.Granularity][]int64{events.GranularityDay: {4}, events.GranularityHour: {2, 1}} {
		points, err := store.QueryMetricSeries(ctx, app, "prod", "signup", g, day, day.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, p := range points {
			got = append(got, p.Count)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", g, got, want)
		}
	}
}
