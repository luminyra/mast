//go:build integration

package persistence_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/errs"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// app is the app of every test, each of which has a schema of its own.
const app = "shop"

// open returns a schema of its own with mast's tables, in the PostgreSQL of
// MAST_TEST_DATABASE_URL.
func open(t testing.TB) *cask.DB {
	t.Helper()
	return openHooked(t, nil)
}

// openHooked is open with a hook. The schema names the connections too, for
// waitsForLock.
func openHooked(t testing.TB, hook cask.Hook) *cask.DB {
	t.Helper()
	u, err := url.Parse(casktest.URL(t, "MAST_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	params.Set("application_name", params.Get("search_path"))
	u.RawQuery = params.Encode()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: u.String()}, cask.Config{Dialect: cask.Postgres, Hook: hook})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(t.Context(), migrations.FS); err != nil {
		t.Fatal(err)
	}
	return db
}

// waitsForLock returns true once a connection of db waits for a lock, or
// false if done has a result first, which it leaves there. However slow the
// machine is, one of them comes.
func waitsForLock(ctx context.Context, t *testing.T, db *cask.DB, done chan error) bool {
	t.Helper()
	for {
		select {
		case err := <-done:
			done <- err
			return false
		default:
		}
		waiting, err := db.Get[int](ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE application_name = current_setting('application_name') AND wait_event_type = 'Lock'`, cask.Args{})
		if err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return true
		}
		time.Sleep(time.Millisecond)
	}
}

// A row that is not there is an answer, not an error: an environment starts
// with neither a release nor a draft.
func TestFirstReleaseOfAnEnvironment(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewFlagStore(db)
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
func arrived(id, subject string, at time.Time) events.Event {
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
func rollUp(t *testing.T, store *persistence.EventStore) (hours, days [][2]int64) {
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
	store := persistence.NewEventStore(db)
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -5)
	insert(t, store,
		arrived("1", "ann", day.Add(time.Hour)),
		arrived("2", "ann", day.Add(9*time.Hour+5*time.Minute)),
		arrived("3", "bob", day.Add(9*time.Hour+50*time.Minute)),
		arrived("4", "bob", day.Add(9*time.Hour+55*time.Minute)),
	)
	hours, days := rollUp(t, store)
	if want := [][2]int64{{1, 1}, {3, 2}}; !slices.Equal(hours, want) {
		t.Errorf("hours = %v, want %v", hours, want)
	}
	if want := [][2]int64{{4, 2}}; !slices.Equal(days, want) {
		t.Errorf("days = %v, want %v", days, want)
	}

	// The first batch arrived long ago; only what it touched since counts.
	exec(t, db, `UPDATE events SET received_at = received_at - interval '1 hour'`)
	exec(t, db, `UPDATE metric_rollups SET event_count = 0 WHERE granularity = 'hour'`)
	insert(t, store, arrived("5", "cat", day.Add(9*time.Hour)))
	hours, days = rollUp(t, store)
	if want := [][2]int64{{0, 1}, {4, 3}}; !slices.Equal(hours, want) {
		t.Errorf("hours after a late event = %v, want the second alone counted again: %v", hours, want)
	}
	if want := [][2]int64{{5, 3}}; !slices.Equal(days, want) {
		t.Errorf("days after a late event = %v, want %v", days, want)
	}
}

func exec(t *testing.T, db *cask.DB, query string) {
	t.Helper()
	if _, err := db.Exec(t.Context(), query, cask.Args{}); err != nil {
		t.Fatal(err)
	}
}

// A user links an anonymous ID that nobody has, or that is theirs already. A
// backend may move one from a user to another.
func TestClaimIdentityOnPostgres(t *testing.T) {
	store := persistence.NewEventStore(open(t))
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	owner := func(want string) {
		t.Helper()
		if got, err := store.ResolveAliases(t.Context(), app, []string{"anon"}); err != nil || got["anon"] != want {
			t.Errorf("anon is %v's, %v, want %s's", got, err, want)
		}
	}
	for _, subject := range []string{"ann", "ann"} {
		if err := svc.ClaimIdentity(t.Context(), app, "anon", subject); err != nil {
			t.Error(err)
		}
	}
	if err := svc.ClaimIdentity(t.Context(), app, "anon", "bob"); err == nil {
		t.Error("bob takes ann's anonymous ID")
	}
	owner("ann")
	if err := svc.AliasIdentity(t.Context(), app, "anon", "bob"); err != nil {
		t.Error(err)
	}
	owner("bob")
}

// A batch goes in at once: what is stored already, or twice in it, stays out,
// and what an event holds comes back as it was.
func TestIngestOnPostgres(t *testing.T) {
	db := open(t)
	store := persistence.NewEventStore(db)
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	ctx := t.Context()
	if err := svc.AliasIdentity(ctx, app, "anon", "ann"); err != nil {
		t.Fatal(err)
	}
	insert(t, store, arrived("old", "u", time.Now()))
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
			} else if code, _ := errs.Code.From(err); code != fault.CodeConflict {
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

// Who an event counts for, in experiments, series and the list: an anonymous
// ID is nobody's until it is linked, and then only what had come by then.
func TestPeopleOnPostgres(t *testing.T) {
	store := persistence.NewEventStore(open(t))
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	at := time.Now().UTC().Truncate(time.Hour).Add(-24 * time.Hour)
	event := func(name, subject, anonymous string) events.Event {
		return events.Event{Name: name, SubjectID: subject, AnonymousID: anonymous, OccurredAt: at, Properties: map[string]any{"flag": "pay", "variant": "on"}}
	}
	visit := func(anonymous string) {
		t.Helper()
		for _, name := range []string{events.ExposureEventName, "signup"} {
			if res, err := svc.IngestFrom(t.Context(), app, appevents.Reporter{}, []events.Event{event(name, "", anonymous)}, time.Time{}); err != nil || res.Accepted != 1 {
				t.Fatal(res, err)
			}
		}
	}
	people := func(want ...string) {
		t.Helper()
		exposures, err := store.ListExposures(t.Context(), app, "prod", "pay", time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		outcomes, err := store.ListOutcomes(t.Context(), app, "prod", []string{"signup"}, time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var seen, signed []string
		for _, e := range exposures {
			seen = append(seen, e.SubjectID)
		}
		for _, o := range outcomes {
			signed = append(signed, o.SubjectID)
		}
		slices.Sort(seen)
		slices.Sort(signed)
		if !slices.Equal(seen, want) || !slices.Equal(signed, want) {
			t.Errorf("exposed %v, signed up %v, want %v", seen, signed, want)
		}
		hours, _ := rollUp(t, store)
		if n := int64(len(slices.Compact(slices.Clone(want)))); len(hours) != 1 || hours[0] != [2]int64{int64(len(want)), n} {
			t.Errorf("series = %v, want %d of %d people", hours, len(want), n)
		}
	}

	if _, err := svc.IngestBatch(t.Context(), app, []events.Event{event(events.ExposureEventName, "bob", ""), event("signup", "bob", "")}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	visit("bob") // somebody else, who says so
	visit("a-1")
	people("anon:a-1", "anon:bob", "bob")
	if err := svc.ClaimIdentity(t.Context(), app, "a-1", "ann"); err != nil {
		t.Fatal(err)
	}
	people("ann", "anon:bob", "bob")
	visit("a-1") // after the link, by whoever knows the ID
	people("ann", "anon:a-1", "anon:bob", "bob")
	// Linking again does not take in what came between, whoever does it.
	if err := svc.ClaimIdentity(t.Context(), app, "a-1", "ann"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AliasIdentity(t.Context(), app, "a-1", "ann"); err != nil {
		t.Fatal(err)
	}
	people("ann", "anon:a-1", "anon:bob", "bob")

	// A backend that says anon:<ID> means the visitor, linked or not, and one
	// that sends the anonymous ID alone the user.
	for _, who := range [][2]string{{"anon:a-1", ""}, {"", "a-1"}} {
		if res, err := svc.IngestBatch(t.Context(), app, []events.Event{event(events.ExposureEventName, who[0], who[1]), event("signup", who[0], who[1])}, time.Time{}); err != nil || res.Accepted != 2 {
			t.Fatal(res, err)
		}
	}
	people("ann", "ann", "anon:a-1", "anon:a-1", "anon:bob", "bob")

	for subject, want := range map[string]int{"bob": 2, "anon:bob": 2, "a-1": 0, "anon:a-1": 8, "anon:": 0, "": 12} {
		if list, _, err := svc.ListRecentEvents(t.Context(), app, "", "", subject, "", 100); err != nil || len(list) != want {
			t.Errorf("events of %q = %d, %v, want %d", subject, len(list), err, want)
		}
	}
}

// An ID that a browser takes first does not keep a backend's event out.
func TestEventIDsOfClientsAndBackendsOnPostgres(t *testing.T) {
	store := persistence.NewEventStore(open(t))
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	order := []events.Event{{EventID: "order-1", Name: "signup", AnonymousID: "a", OccurredAt: time.Now()}}
	for i, want := range []int{1, 0} {
		if res, err := svc.IngestFrom(t.Context(), app, appevents.Reporter{}, order, time.Time{}); err != nil || res.Accepted != want {
			t.Errorf("a client's, %d: %+v, %v", i, res, err)
		}
		if res, err := svc.IngestFrom(t.Context(), app, appevents.Reporter{SubjectID: "ann"}, order, time.Time{}); err != nil || res.Accepted != want {
			t.Errorf("a user's, %d: %+v, %v", i, res, err)
		}
		if res, err := svc.IngestBatch(t.Context(), app, order, time.Time{}); err != nil || res.Accepted != want {
			t.Errorf("the backend's, %d: %+v, %v", i, res, err)
		}
	}
}
