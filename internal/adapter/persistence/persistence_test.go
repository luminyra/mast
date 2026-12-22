package persistence_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/luminyra/cask"
	"github.com/luminyra/errs"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// open returns PostgreSQL at MAST_TEST_DATABASE_URL, a database that tests
// may write to, or skips the test.
func open(t testing.TB) *cask.DB {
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
	if rel, err := svc.PublishRelease(ctx, app, "prod", appflags.Publication{DocumentJSON: `{"flags":{}}`}, appflags.Actor{}); err != nil || rel.Version != 1 {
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

// arrived returns a signup of subject that occurred at and reached mast now.
func arrived(app, id, subject string, at time.Time) events.Event {
	return events.Event{EventID: id, AppID: app, Env: "prod", Name: "signup", SubjectID: subject, OccurredAt: at, ReceivedAt: time.Now().UTC()}
}

func insert(t *testing.T, store *persistence.EventStore, batch ...events.Event) {
	t.Helper()
	if _, err := store.InsertEvents(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
}

// rollUp brings both series up to date and returns their counts of signups
// and of people, bucket by bucket.
func rollUp(t *testing.T, store *persistence.EventStore, app string) (hours, days [][2]int64) {
	t.Helper()
	series := map[events.Granularity][][2]int64{}
	for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
		now := time.Now().UTC()
		if _, err := store.RollUp(t.Context(), g, now); err != nil {
			t.Fatal(err)
		}
		points, err := store.QueryMetricSeries(t.Context(), app, "prod", "signup", g, now.AddDate(0, 0, -20), now)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range points {
			series[g] = append(series[g], [2]int64{p.Count, p.UniqueSubjects})
		}
	}
	return series[events.GranularityHour], series[events.GranularityDay]
}

// An event counts in the hour and the day it occurred in, however late it
// arrives, and a day is always counted from midnight. Hours that nothing
// reached are left alone.
func TestRollUpFollowsArrivals(t *testing.T) {
	db := open(t)
	store, app := persistence.NewEventStore(db), testApp(t, db)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	insert(t, store,
		arrived(app, "1", "ann", day.Add(time.Hour)),
		arrived(app, "2", "ann", day.Add(9*time.Hour+5*time.Minute)),
		arrived(app, "3", "bob", day.Add(9*time.Hour+50*time.Minute)),
		arrived(app, "4", "bob", day.Add(9*time.Hour+55*time.Minute)),
	)
	hours, days := rollUp(t, store, app)
	if want := [][2]int64{{1, 1}, {3, 2}}; !slices.Equal(hours, want) {
		t.Errorf("hours = %v, want %v", hours, want)
	}
	if want := [][2]int64{{4, 2}}; !slices.Equal(days, want) {
		t.Errorf("days = %v, want %v", days, want)
	}

	// The first batch arrived long ago; only what it touched since counts.
	exec(t, db, `UPDATE events SET received_at = received_at - interval '1 hour' WHERE app_id = @app`, app)
	exec(t, db, `UPDATE metric_rollups SET event_count = 100 WHERE app_id = @app AND granularity = 'hour'`, app)
	insert(t, store, arrived(app, "5", "cat", day.Add(9*time.Hour)))
	hours, days = rollUp(t, store, app)
	if want := [][2]int64{{100, 1}, {4, 3}}; !slices.Equal(hours, want) {
		t.Errorf("hours after a late event = %v, want the second alone counted again: %v", hours, want)
	}
	if want := [][2]int64{{5, 3}}; !slices.Equal(days, want) {
		t.Errorf("days after a late event = %v, want %v", days, want)
	}
}

func exec(t *testing.T, db *cask.DB, query, app string) {
	t.Helper()
	if _, err := db.Exec(t.Context(), query, cask.Args{"app": app}); err != nil {
		t.Fatal(err)
	}
}

// A batch goes in at once: what is stored already, or twice in it, stays out,
// and what an event holds comes back as it was.
func TestIngestOnPostgres(t *testing.T) {
	db := open(t)
	store, app := persistence.NewEventStore(db), testApp(t, db)
	svc := appevents.New(store, nil, nil, nil, nil, nil)
	ctx := t.Context()
	if err := svc.AliasIdentity(ctx, app, "anon", "ann"); err != nil {
		t.Fatal(err)
	}
	insert(t, store, arrived(app, "old", "u", time.Now()))
	value := 19.99
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	res, err := svc.IngestBatch(ctx, app, []events.Event{
		{EventID: "old", Name: "signup", SubjectID: "u"},
		{EventID: "new", Name: "signup", AnonymousID: "anon", OrgID: "org", Source: "web", Value: &value, OccurredAt: at,
			Properties: map[string]any{"plan": "pro\x00", "nested": map[string]any{"n": 1.5}}},
		{EventID: "new", Name: "signup", SubjectID: "again"},
		{EventID: "bare", Name: "signup", AnonymousID: "stranger"},
		{EventID: "bad\x00", Name: "signup", SubjectID: "u", Properties: map[string]any{"why": "nul"}},
	}, time.Time{})
	if err != nil || res.Accepted != 2 || res.Deduplicated != 2 || res.Rejected != 1 {
		t.Fatalf("IngestBatch = %+v, %v", res, err)
	}
	list, _, err := svc.ListRecentEvents(ctx, app, "", "", "ann", "", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListRecentEvents = %+v, %v", list, err)
	}
	got := list[0]
	if got.EventID != "new" || got.OrgID != "org" || got.Source != "web" || got.Value == nil || *got.Value != value || !got.OccurredAt.Equal(at) ||
		got.Properties["plan"] != "pro" || got.Properties["nested"].(map[string]any)["n"] != 1.5 {
		t.Errorf("stored %+v", got)
	}
	if errs, _, err := svc.ListIngestErrors(ctx, app, "", 10); err != nil || len(errs) != 1 || errs[0].EventID != "bad" || errs[0].PayloadJSON != `{"why": "nul"}` {
		t.Errorf("ListIngestErrors = %+v, %v", errs, err)
	}
}

// Of releases and drafts written at the same time from the same one, the
// first is kept and the others are conflicts; kill switches are all applied.
func TestConcurrentReleases(t *testing.T) {
	db := open(t)
	app := testApp(t, db)
	ctx := t.Context()
	svc := appflags.New(persistence.NewFlagStore(db), nil, nil, nil)
	const n = 8
	doc := `{"flags":{"f0":{"default":"on"},"f1":{"default":"on"},"f2":{"default":"on"},"f3":{"default":"on"},"f4":{"default":"on"},"f5":{"default":"on"},"f6":{"default":"on"},"f7":{"default":"on"}}}`
	race := func(what string, want int, do func(i int) error) {
		t.Helper()
		out := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() { out[i] = do(i) })
		}
		wg.Wait()
		done := 0
		for _, err := range out {
			if err == nil {
				done++
			} else if code, _ := errs.Code.From(err); code != domain.CodeConflict {
				t.Errorf("%s = %v, want a conflict", what, err)
			}
		}
		if done != want {
			t.Errorf("%s: %d of %d done, want %d", what, done, n, want)
		}
	}
	race("publish", 1, func(int) error {
		_, err := svc.PublishRelease(ctx, app, "prod", appflags.Publication{DocumentJSON: doc}, appflags.Actor{})
		return err
	})
	race("save", 1, func(int) error {
		_, err := svc.PutDraft(ctx, app, "prod", doc, 1, 0, appflags.Actor{})
		return err
	})
	race("kill", n, func(i int) error {
		_, err := svc.KillFlag(ctx, app, "prod", fmt.Sprintf("f%d", i), true, "", appflags.Actor{})
		return err
	})
	rel, err := svc.GetRelease(ctx, app, "prod", 0)
	if err != nil || rel.Version != n+1 {
		t.Fatalf("latest = v%d, %v, want v%d", rel.Version, err, n+1)
	}
	for key, f := range rel.Document.Flags {
		if !f.Killed {
			t.Errorf("%s is live again", key)
		}
	}
	// A draft that is saved again is never at a revision it had before.
	d, err := svc.GetDraft(ctx, app, "prod")
	if err != nil || d.Revision == 0 {
		t.Fatalf("draft = %+v, %v", d, err)
	}
	again, err := svc.PutDraft(ctx, app, "prod", doc, n+1, d.Revision, appflags.Actor{})
	if err != nil || again.Revision <= d.Revision {
		t.Errorf("saved again = %+v, %v", again, err)
	}
}
