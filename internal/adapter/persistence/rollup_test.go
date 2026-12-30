//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// More history than one run has time for is counted over several, each going
// on where the last one stopped, and every one of them counts the current
// hour and day. A run's time is up after a number of hours it counted, not
// after a while, so that it ends at the same place on any machine.
func TestRollUpCatchesUp(t *testing.T) {
	const (
		names   = 5
		buckets = names * 72 // 5 events an hour, each of another name, for 3 days
		perRun  = 33         // those of the current hour, 5 hours and a part of one
	)
	var timeUp context.CancelFunc // set while a run has a limit
	left := 0
	db := openHooked(t, func(ctx context.Context, s cask.Statement) (context.Context, func(error)) {
		if timeUp != nil && strings.Contains(s.SQL, "INSERT INTO metric_rollups") {
			if left == 0 {
				timeUp()
			}
			left--
		}
		return ctx, func(error) {}
	})
	store := persistence.NewEventStore(db)
	now := time.Date(2026, 12, 23, 10, 30, 0, 0, time.UTC)
	if _, err := db.Exec(t.Context(), `
		INSERT INTO events (app_id, event_id, env, name, subject_id, occurred_at, received_at)
		SELECT @app, n || '-' || h, 'prod', CASE n WHEN 1 THEN 'signup' ELSE 'ev' || n END, 'u', @now::timestamptz - h * interval '1 hour', @now::timestamptz - h * interval '1 hour'
		FROM generate_series(1, @names::int) n, generate_series(0, @buckets::int / @names::int - 1) h`,
		cask.Args{"app": app, "now": now, "names": names, "buckets": buckets}); err != nil {
		t.Fatal(err)
	}
	current := func(g events.Granularity, length time.Duration) int64 {
		t.Helper()
		points, err := store.QueryMetricSeries(t.Context(), app, "prod", "signup", g, now.Truncate(length), now)
		if err != nil {
			t.Fatal(err)
		}
		if len(points) == 0 {
			return 0
		}
		return points[0].Count
	}
	today := int64(now.Hour()) + 1

	counted, runs := 0, 0
	for done := false; !done; runs++ {
		// Another event in every run's hour.
		e := arrived(fmt.Sprintf("new-%d", runs), "ann", now)
		e.ReceivedAt = now
		insert(t, store, e)
		ctx, cancel := context.WithCancel(t.Context())
		left, timeUp = perRun, cancel
		_, err := store.RollUp(ctx, events.GranularityHour, now)
		cut := ctx.Err() != nil
		timeUp = nil
		cancel()
		if (err != nil) != cut {
			t.Fatalf("run %d = %v, cut short: %t", runs, err, cut)
		}
		before := counted
		if counted, err = db.Get[int](t.Context(), `SELECT count(*) FROM metric_rollups WHERE granularity = 'hour'`, cask.Args{}); err != nil {
			t.Fatal(err)
		}
		if n := current(events.GranularityHour, time.Hour); n != int64(runs)+2 {
			t.Errorf("run %d counts %d events in the current hour, want %d", runs, n, runs+2)
		}
		if _, err := store.RollUp(t.Context(), events.GranularityDay, now); err != nil {
			t.Fatal(err)
		}
		if n := current(events.GranularityDay, 24*time.Hour); n != today+int64(runs)+1 {
			t.Errorf("run %d counts %d events today, want %d", runs, n, today+int64(runs)+1)
		}
		// The days are counted to now, so this is how far the hours are. A run
		// on a machine slow enough stops by itself, without an error.
		to, err := store.CountedTo(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if done = to.Equal(now); !done && counted <= before {
			t.Fatalf("run %d got nowhere: %d of %d hours counted", runs, counted, buckets)
		}
	}
	if counted != buckets {
		t.Errorf("%d hours counted, want %d", counted, buckets)
	}
	if runs < buckets/perRun {
		t.Errorf("all counted in %d runs: the test proves nothing", runs)
	}
	t.Logf("%d hours in %d runs", counted, runs)
	if n, err := store.RollUp(t.Context(), events.GranularityHour, now); err != nil || n != names {
		t.Errorf("once caught up a run counts %d hours, %v; want the current one alone", n, err)
	}
}

// The archive of the first mast cut through an hour. What is left of one is
// no reason to lower what was counted from all of it.
func TestRollUpDoesNotLowerCounts(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	insert(t, store,
		arrived("1", "ann", day.Add(9*time.Hour)),
		arrived("2", "bob", day.Add(9*time.Hour+10*time.Minute)),
		arrived("3", "cat", day.Add(9*time.Hour+50*time.Minute)),
		arrived("4", "cat", day.Add(10*time.Hour)),
	)
	rollUp(t, store)
	exec(t, db, `DELETE FROM events WHERE event_id IN ('1', '2')`)
	exec(t, db, `DELETE FROM job_progress`) // as an upgrade leaves it
	hours, days := rollUp(t, store)
	if want := [][2]int64{{3, 3}, {1, 1}}; !slices.Equal(hours, want) {
		t.Errorf("hours = %v, want %v", hours, want)
	}
	if want := [][2]int64{{4, 3}}; !slices.Equal(days, want) {
		t.Errorf("days = %v, want %v", days, want)
	}
	// Of the same events there may be fewer people, once two are known to be
	// one.
	insert(t, store, events.Event{EventID: "5", AppID: app, Env: "prod", Name: "signup", AnonymousID: "anon", OccurredAt: day.Add(10 * time.Hour), ReceivedAt: time.Now().UTC()})
	if hours, _ = rollUp(t, store); hours[1] != [2]int64{2, 2} {
		t.Errorf("hours = %v, want 2 events of 2 in the second", hours)
	}
	if err := store.UpsertAlias(t.Context(), events.Alias{AppID: app, AnonymousID: "anon", SubjectID: "cat", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if hours, _ = rollUp(t, store); hours[1] != [2]int64{2, 1} {
		t.Errorf("hours = %v, want 2 events of 1 in the second", hours)
	}
}

// What the series has not counted yet is not archived.
func TestArchiveWaitsForTheSeries(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	svc := appevents.New(store, archive.Dir(t.TempDir()), nil, nil, memory.IDs("ev"), nil)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	insert(t, store, arrived("1", "ann", day))
	if n, err := svc.ArchiveBefore(t.Context(), day.AddDate(0, 0, 2), 10); !errors.Is(err, appevents.ErrSeriesBehind) || n != 0 {
		t.Errorf("archived %d, %v before anything was counted", n, err)
	}
	hours, days := rollUp(t, store)
	if want := [][2]int64{{1, 1}}; !slices.Equal(hours, want) || !slices.Equal(days, want) {
		t.Errorf("hours = %v, days = %v, want %v", hours, days, want)
	}
	if n, err := svc.ArchiveBefore(t.Context(), day.AddDate(0, 0, 2), 10); err != nil || n != 1 {
		t.Errorf("archived %d, %v, want 1", n, err)
	}
}

// Series that are a little behind do not hold up the archive, but the days
// they have not reached stay.
func TestArchiveLeavesWhatIsNotCounted(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	svc := appevents.New(store, archive.Dir(t.TempDir()), nil, nil, memory.IDs("ev"), nil)
	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	at := func(id string, at time.Time) events.Event {
		e := arrived(id, "ann", at)
		e.ReceivedAt = at
		return e
	}
	insert(t, store, at("1", today.AddDate(0, 0, -3)))
	counted := now.Add(-47 * time.Hour)
	for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
		if _, err := store.RollUp(t.Context(), g, counted); err != nil {
			t.Fatal(err)
		}
	}
	insert(t, store, at("2", today.Add(-time.Hour)))
	if n, err := svc.ArchiveBefore(t.Context(), now, 10); err != nil || n != 1 {
		t.Errorf("archived %d, %v, want the counted event alone", n, err)
	}
	want := [][2]int64{{1, 1}, {1, 1}}
	if hours, days := rollUp(t, store); !slices.Equal(hours, want) || !slices.Equal(days, want) {
		t.Errorf("hours = %v, days = %v, want %v", hours, days, want)
	}
	if n, err := svc.ArchiveBefore(t.Context(), now, 10); err != nil || n != 1 {
		t.Errorf("archived %d, %v once counted, want 1", n, err)
	}
}

// refuse has the database refuse rows of table for which when holds, with
// PostgreSQL's code for a number out of range.
func refuse(t *testing.T, db *cask.DB, table, when string) {
	t.Helper()
	exec(t, db, `CREATE OR REPLACE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused' USING ERRCODE = '22003'; END $$`)
	exec(t, db, `CREATE TRIGGER refuse BEFORE INSERT ON `+table+` FOR EACH ROW WHEN (`+when+`) EXECUTE FUNCTION refuse()`)
}

// Values beyond the limit, of before there was one, count as events and are in
// no sum, and hold nothing up.
func TestRollUpWithValuesBeyondTheLimit(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	valued := func(id, app string, v float64) events.Event {
		e := arrived(id, "ann", at)
		e.AppID, e.Value = app, &v
		return e
	}
	insert(t, store, valued("1", app, 1.7e308), valued("2", app, 1.7e308), valued("3", app, 7), valued("1", "blog", 5))
	rollUp(t, store)
	for of, want := range map[string]events.MetricPoint{app: {Bucket: at, Count: 3, UniqueSubjects: 1, ValueSum: 7}, "blog": {Bucket: at, Count: 1, UniqueSubjects: 1, ValueSum: 5}} {
		for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
			if got, err := store.QueryMetricSeries(t.Context(), of, "prod", "signup", g, at, at); err != nil || !slices.Equal(got, []events.MetricPoint{want}) {
				t.Errorf("%s by the %s = %+v, %v, want %+v", of, g, got, err, want)
			}
		}
	}
	if got, err := store.ListOutcomes(t.Context(), app, "prod", []string{"signup"}, time.Time{}, time.Time{}); err != nil || len(got) != 1 || got[0].Value != 7 {
		t.Errorf("outcomes = %+v, %v, want the one of 7", got, err)
	}
}

// A bucket that cannot be counted is told of, and holds up no other: neither
// those after it nor the progress, on which the archive waits.
func TestRollUpPassesOverABadBucket(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	now := time.Now().UTC()
	bad := arrived("1", "ann", now.Add(-time.Hour))
	bad.AppID = "bad"
	insert(t, store, bad, arrived("1", "ann", now.AddDate(0, 0, -5)), arrived("2", "ann", now.Add(-time.Hour)))
	refuse(t, db, "metric_rollups", "NEW.app_id = 'bad'")
	for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
		n, err := store.RollUp(t.Context(), g, now)
		if err == nil || !strings.Contains(err.Error(), `1 buckets cannot be counted`) || !strings.Contains(err.Error(), `"signup" in prod of bad`) {
			t.Errorf("by the %s: %v, want the bad bucket named", g, err)
		}
		if n != 2 {
			t.Errorf("by the %s %d buckets are counted, want 2", g, n)
		}
	}
	if to, err := store.CountedTo(t.Context()); err != nil || !to.Equal(now.Truncate(time.Microsecond)) {
		t.Errorf("counted to %v, %v, want %v", to, err, now)
	}

	// Any other failure may be over the next time, so the progress waits.
	exec(t, db, `CREATE OR REPLACE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused' USING ERRCODE = '53100'; END $$`)
	later := now.Add(time.Minute)
	if _, err := store.RollUp(t.Context(), events.GranularityHour, later); err == nil || strings.Contains(err.Error(), "passed over") {
		t.Errorf("with a full disk: %v", err)
	}
	if to, err := store.CountedTo(t.Context()); err != nil || to.After(now) {
		t.Errorf("counted to %v, %v after a failure, want %v still", to, err, now)
	}
}
