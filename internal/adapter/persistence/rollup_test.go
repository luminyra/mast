//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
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
// hour and day.
func TestRollUpCatchesUp(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	now := time.Now().UTC()
	// 5 events an hour, each of another name, for 30 days: 3,600 hours.
	const buckets = 3600
	if _, err := db.Exec(t.Context(), `
		INSERT INTO events (app_id, event_id, env, name, subject_id, occurred_at, received_at)
		SELECT @app, n || '-' || h, 'prod', CASE n WHEN 1 THEN 'signup' ELSE 'ev' || n END, 'u', @now::timestamptz - h * interval '1 hour', @now::timestamptz - h * interval '1 hour'
		FROM generate_series(1, 5) n, generate_series(0, 719) h`, cask.Args{"app": app, "now": now}); err != nil {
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
		if runs == 60 {
			t.Fatalf("%d of %d hours counted after %d runs", counted, buckets, runs)
		}
		// Another event in every run's hour.
		e := arrived("new-"+time.Now().Format(time.RFC3339Nano), "ann", now)
		e.ReceivedAt = now
		insert(t, store, e)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		_, err := store.RollUp(ctx, events.GranularityHour, now)
		cancel()
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		done = err == nil
		before := counted
		if counted, err = db.Get[int](t.Context(), `SELECT count(*) FROM metric_rollups WHERE granularity = 'hour'`, cask.Args{}); err != nil {
			t.Fatal(err)
		}
		if counted <= before && !done {
			t.Errorf("run %d got nowhere: %d hours counted", runs, counted)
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
	}
	if counted != buckets {
		t.Errorf("%d hours counted, want %d", counted, buckets)
	}
	if runs < 2 {
		t.Errorf("all counted in %d run: the test proves nothing", runs)
	}
	t.Logf("%d hours in %d runs", counted, runs)
	if n, err := store.RollUp(t.Context(), events.GranularityHour, now); err != nil || n > 20 {
		t.Errorf("once caught up a run counts %d hours, %v; want the last ones alone", n, err)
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
