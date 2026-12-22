package persistence_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/ids"
	"github.com/luminyra/mast/internal/adapter/limits"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/resil"
	"github.com/luminyra/vane"
)

// BenchmarkIngest stores batches of 500 events, all of them with an
// anonymous ID, as a full request of the SDK or an edge client does.
func BenchmarkIngest(b *testing.B) {
	for _, outboxed := range []bool{false, true} {
		b.Run(fmt.Sprintf("outbox=%v", outboxed), func(b *testing.B) {
			db := open(b)
			ctx := b.Context()
			counters, err := resil.NewSQLCounterStore(db.Pool(), "mast_limits")
			if err != nil {
				b.Fatal(err)
			}
			if err := counters.CreateTable(ctx); err != nil {
				b.Fatal(err)
			}
			limiter, err := limits.New(counters, 1_000_000_000, time.Minute, func(err error) { b.Error(err) })
			if err != nil {
				b.Fatal(err)
			}
			gen, err := ids.New(ctx, 1, "ev_")
			if err != nil {
				b.Fatal(err)
			}
			pub := &outbound.Publisher{DB: db, IDs: gen.Next}
			if outboxed {
				pub.Outbox = newOutbox(b, db)
			}
			svc := appevents.New(persistence.NewEventStore(db), nil, limiter, pub, gen, nil)
			app := testApp(b, db)
			n := 0
			for b.Loop() {
				batch := make([]events.Event, 500)
				for i := range batch {
					n++
					batch[i] = events.Event{
						EventID: fmt.Sprintf("%s-%d", app, n), Name: "page.viewed", AnonymousID: fmt.Sprintf("anon-%d", n%5000),
						Properties: map[string]any{"path": "/pricing", "plan": "pro"},
					}
				}
				res, err := svc.IngestBatch(ctx, app, batch, time.Time{})
				if err != nil || res.Accepted != len(batch) {
					b.Fatalf("IngestBatch = %+v, %v", res, err)
				}
			}
		})
	}
}

// BenchmarkSnapshot evaluates every flag of an environment for one caller,
// as each request of an edge client does.
func BenchmarkSnapshot(b *testing.B) {
	for _, flags := range []int{20, 200} {
		b.Run(fmt.Sprintf("flags=%d", flags), func(b *testing.B) {
			svc, app := releasedFlags(b, flags)
			for b.Loop() {
				if _, err := svc.Snapshot(b.Context(), app, "prod", vane.Context{Subject: "u-1"}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkEvaluate evaluates one flag of an environment.
func BenchmarkEvaluate(b *testing.B) {
	svc, app := releasedFlags(b, 200)
	for b.Loop() {
		if _, err := svc.Evaluate(b.Context(), app, "prod", "flag-7", vane.Context{Subject: "u-1"}, false); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPoll asks for a release newer than the latest and waits a
// moment: what a replica that is up to date costs, sleep aside.
func BenchmarkPoll(b *testing.B) {
	svc, app := releasedFlags(b, 200)
	for b.Loop() {
		if _, changed, err := svc.PollRelease(b.Context(), app, "prod", 1, time.Nanosecond); err != nil || changed {
			b.Fatalf("PollRelease = %v, %v", changed, err)
		}
	}
}

func releasedFlags(b *testing.B, n int) (*appflags.Service, string) {
	db := open(b)
	app := testApp(b, db)
	list := make([]string, n)
	for i := range list {
		list[i] = fmt.Sprintf(`"flag-%d":{"default":"off","rules":[{"id":"staff","roles":["staff"],"serve":"on"},{"id":"ramp","percent":25,"serve":"on"}]}`, i)
	}
	store := persistence.NewFlagStore(db)
	doc := `{"flags":{` + strings.Join(list, ",") + `}}`
	if _, err := db.Exec(b.Context(), `INSERT INTO flag_releases (app_id, env, version, document_json, sha256, published_at) VALUES (@app, 'prod', 1, @doc::jsonb, '', now())`,
		cask.Args{"app": app, "doc": doc}); err != nil {
		b.Fatal(err)
	}
	return appflags.New(store, nil, nil, nil), app
}

func newOutbox(tb testing.TB, db *cask.DB) *outbox.Outbox {
	tb.Helper()
	box, err := outbox.New(db.Pool(), outbox.Config{Table: "mast_events_outbox", Dialect: outbox.Postgres})
	if err != nil {
		tb.Fatal(err)
	}
	for _, stmt := range box.Schema() {
		if _, err := db.Exec(tb.Context(), stmt); err != nil {
			tb.Fatal(err)
		}
	}
	return box
}

// testApp returns an app ID of its own and removes the app's rows when the
// test ends.
func testApp(tb testing.TB, db *cask.DB) string {
	tb.Helper()
	app := fmt.Sprintf("test-%d", time.Now().UnixNano())
	tb.Cleanup(func() {
		ctx := context.WithoutCancel(tb.Context())
		for _, table := range []string{
			"flag_drafts", "flag_releases", "flag_instances", "events", "event_schemas", "ingest_errors",
			"identity_aliases", "metric_rollups", "experiments", "experiment_results",
		} {
			if _, err := db.Exec(ctx, `DELETE FROM `+table+` WHERE app_id = @app`, cask.Args{"app": app}); err != nil {
				tb.Errorf("clean %s: %v", table, err)
			}
		}
		_, _ = db.Exec(ctx, `DELETE FROM mast_events_outbox WHERE convert_from(envelope,'UTF8') LIKE @app`, cask.Args{"app": "%" + app + "%"})
	})
	return app
}

// BenchmarkRollUp brings the series up to date while an app sends 10,000
// events a minute, its limit, and has done so for two hours.
func BenchmarkRollUp(b *testing.B) {
	db := open(b)
	store, app := persistence.NewEventStore(db), testApp(b, db)
	if _, err := db.Exec(b.Context(), `
		INSERT INTO events (app_id, event_id, env, name, subject_id, anonymous_id, value, occurred_at, received_at)
		SELECT @app, i::text, 'prod', (ARRAY['page.viewed','signup','order.paid','search','$mast.exposure'])[1 + i % 5],
			CASE WHEN i % 3 = 0 THEN '' ELSE 'u' || (random() * 50000)::int END, 'a' || (random() * 50000)::int, random(), t, t
		FROM (SELECT i, now() - i * interval '6 milliseconds' AS t FROM generate_series(1200000, 1, -1) i) s`,
		cask.Args{"app": app}); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(b.Context(), `ANALYZE events`); err != nil {
		b.Fatal(err)
	}
	for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
		b.Run(string(g), func(b *testing.B) {
			for b.Loop() {
				if _, err := store.RollUp(b.Context(), g, time.Now()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkArchive moves 100,000 events to a directory.
func BenchmarkArchive(b *testing.B) {
	db := open(b)
	app := testApp(b, db)
	svc := appevents.New(persistence.NewEventStore(db), archive.Dir(b.TempDir()), nil, nil, nil, nil)
	for b.Loop() {
		b.StopTimer()
		if _, err := db.Exec(b.Context(), `
			INSERT INTO events (app_id, event_id, env, name, subject_id, properties_json, occurred_at, received_at)
			SELECT @app, 'a' || i, 'prod', 'viewed', 'u' || i, '{"plan":"pro","page":"/pricing"}', at, at
			FROM generate_series(1, 100000) i, LATERAL (SELECT now() - interval '60 days' - i * interval '1 second' AS at)`,
			cask.Args{"app": app}); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if n, err := svc.ArchiveBefore(b.Context(), time.Now().Add(-30*24*time.Hour), 10000); err != nil || n != 100000 {
			b.Fatal(n, err)
		}
	}
}
