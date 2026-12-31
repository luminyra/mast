//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/ids"
	"github.com/luminyra/mast/internal/adapter/limits"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/memory"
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
			limiter, err := limits.New(counters, limits.Config{Backend: 1_000_000_000, Window: time.Minute}, func(err error) { b.Error(err) })
			if err != nil {
				b.Fatal(err)
			}
			node := &ids.Node{DB: db, ID: 1, TTL: time.Hour, Logger: slog.New(slog.DiscardHandler)}
			if err := node.Claim(ctx); err != nil {
				b.Fatal(err)
			}
			gen, err := ids.New(ctx, node, "ev_")
			if err != nil {
				b.Fatal(err)
			}
			pub := &outbound.Publisher{DB: db, IDs: gen.Next}
			if outboxed {
				pub.Outbox = newOutbox(b, db)
			}
			svc := appevents.New(persistence.NewEventStore(db), nil, limiter, pub, gen, nil)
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
		if _, err := svc.Evaluate(b.Context(), app, "prod", "flag-7", vane.Context{Subject: "u-1"}, false, ""); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPoll asks for a release newer than the latest and waits a
// moment: what a replica that is up to date costs, sleep aside.
func BenchmarkPoll(b *testing.B) {
	svc, app := releasedFlags(b, 200)
	for b.Loop() {
		if p, err := svc.PollRelease(b.Context(), app, "prod", appflags.Poll{Since: 1, Wait: time.Nanosecond}); err != nil || p.Changed {
			b.Fatalf("PollRelease = %v, %v", p.Changed, err)
		}
	}
}

func releasedFlags(b *testing.B, n int) (*appflags.Service, string) {
	db := open(b)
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

// BenchmarkRollUp brings the series up to date while an app sends 10,000
// events a minute, its limit, and has done so for two hours.
func BenchmarkRollUp(b *testing.B) {
	db := open(b)
	store := persistence.NewEventStore(db)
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
	store := persistence.NewEventStore(db)
	svc := appevents.New(store, archive.Dir(b.TempDir()), nil, nil, memory.IDs("ev"), nil)
	for _, g := range []events.Granularity{events.GranularityHour, events.GranularityDay} {
		if _, err := store.RollUp(b.Context(), g, time.Now()); err != nil {
			b.Fatal(err)
		}
	}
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

// BenchmarkErase deletes one user with 20 events from an app that has 100,000.
func BenchmarkErase(b *testing.B) {
	db := open(b)
	ctx := b.Context()
	newOutbox(b, db)
	queue, err := hail.NewQueue(db.Pool(), hail.QueueConfig{Table: persistence.WebhookTable, TxOf: db.TxOf})
	if err != nil {
		b.Fatal(err)
	}
	if err := queue.CreateTables(ctx); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO events (app_id, event_id, name, subject_id, properties_json, occurred_at, received_at)
		SELECT @app, 'ev_' || md5(i::text), 'viewed', 'user_' || lpad((i % 5000)::text, 8, '0'), jsonb_build_object('path', '/pricing', 'n', i), now(), now()
		FROM generate_series(1, 100000) i`, cask.Args{"app": app}); err != nil {
		b.Fatal(err)
	}
	svc := appevents.New(persistence.NewEventStore(db), nil, nil, nil, memory.IDs("ev"), nil)
	n := 0
	for b.Loop() {
		n++
		if _, err := svc.EraseUser(ctx, app, fmt.Sprintf("user_%08d", n)); err != nil {
			b.Fatal(err)
		}
		if done, err := svc.EraseStored(ctx, time.Minute); err != nil || done != 1 {
			b.Fatalf("EraseStored = %d, %v", done, err)
		}
	}
}

// BenchmarkPurge starts the deletion of 50 users, each with two anonymous IDs,
// while 50,000 events of 5,000 users wait to be sent, 500 of them theirs.
func BenchmarkPurge(b *testing.B) {
	const users, waiting = 50, 50000
	db := open(b)
	ctx := b.Context()
	newOutbox(b, db)
	queue, err := hail.NewQueue(db.Pool(), hail.QueueConfig{Table: persistence.WebhookTable, TxOf: db.TxOf})
	if err != nil {
		b.Fatal(err)
	}
	if err := queue.CreateTables(ctx); err != nil {
		b.Fatal(err)
	}
	if _, err := db.Exec(ctx, `
		INSERT INTO `+persistence.OutboxTable+` (lane, envelope, retry_at)
		SELECT 0, convert_to('{"ID":"' || i || '","Payload":"' || translate(encode(convert_to(
			'{"type":"event.ingested","timestamp":"2026-12-25T00:00:00Z","data":{"eventId":"ev_' || i || '","appId":"' || @app || '","userId":"user_' || lpad((i % 5000)::text, 8, '0')
			|| '","env":"prod","name":"viewed","subjectId":"user_' || lpad((i % 5000)::text, 8, '0') || '","anonymousId":"device_' || md5(i::text)
			|| '","properties":{"path":"/pricing","title":"' || repeat('x', 200) || '"},"occurredAt":"2026-12-25T00:00:00Z"}}', 'UTF8'), 'base64'), E'\n', '') || '"}', 'UTF8'), 0
		FROM generate_series(1, @n::int) i`, cask.Args{"app": app, "n": waiting}); err != nil {
		b.Fatal(err)
	}
	var erasures []events.Erasure
	var visitors []events.ErasedVisitor
	for i := range users {
		e := events.NewErasure(app, fmt.Sprintf("user_%08d", i), time.Now())
		erasures = append(erasures, e)
		for n := range 2 {
			visitors = append(visitors, events.ErasedVisitor{ErasureID: e.ID, AnonymousID: fmt.Sprintf("phone_%d_%d", i, n), Until: time.Now()})
		}
	}
	store := persistence.NewEventStore(db)
	undo := errors.New("once more")
	for b.Loop() {
		if err := db.Tx(ctx, func(ctx context.Context) error {
			if err := store.PurgeErased(ctx, app, erasures, visitors); err != nil {
				return err
			}
			if n, err := db.Get[int](ctx, `SELECT count(*) FROM `+persistence.OutboxTable); err != nil || n != waiting-waiting/5000*users {
				return fmt.Errorf("%d messages left, %w", n, err)
			}
			return undo
		}); !errors.Is(err, undo) {
			b.Fatal(err)
		}
	}
}
