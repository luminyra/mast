//go:build integration

package persistence_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/errs"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// Who is deleted, and who is not.
const (
	ada     = "user_01JADA0000"
	adaAnon = "anon-of-ada-1"
	bob     = "user_01JBOB0000"
)

// world is a mast with an app that Ada and Bob use, and all that it queues.
type world struct {
	db    *cask.DB
	store *persistence.EventStore
	svc   *appevents.Service
	exps  *appexp.Service
	exp   string
}

func newWorld(t *testing.T, objects appevents.Archive) *world {
	t.Helper()
	db := open(t)
	box, err := outbox.New(db.Pool(), outbox.Config{Table: persistence.OutboxTable, Dialect: outbox.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range box.Schema() {
		if _, err := db.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	queue, err := hail.NewQueue(db.Pool(), hail.QueueConfig{Table: persistence.WebhookTable, TxOf: db.TxOf})
	if err != nil {
		t.Fatal(err)
	}
	if err := queue.CreateTables(t.Context()); err != nil {
		t.Fatal(err)
	}
	w := &world{db: db, store: persistence.NewEventStore(db)}
	w.svc = appevents.New(w.store, objects, nil, &outbound.Publisher{
		DB: db, Outbox: box, Queue: queue, Accepts: func(string, event.Type) bool { return true }, IDs: memory.IDs("out").Next,
	}, memory.IDs("ev"), nil)
	w.svc.EraseBatch = 3
	w.exps = appexp.New(persistence.NewExperimentStore(db), w.store, nil, nil, memory.IDs("exp"))
	return w
}

// at sets the time of w, for the test to have a past.
func (w *world) at(now time.Time) {
	w.svc.SetClock(func() time.Time { return now })
	w.exps.SetClock(func() time.Time { return now })
}

func (w *world) report(t *testing.T, batch ...events.Event) appevents.IngestResult {
	t.Helper()
	res, err := w.svc.IngestBatch(t.Context(), app, batch, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// live has Ada and Bob do things in app since start: before and after they
// sign in, from their browser and through the backend, in an experiment.
func (w *world) live(t *testing.T, start time.Time) {
	t.Helper()
	ctx := t.Context()
	w.at(start)
	exp, err := w.exps.Create(ctx, experiments.Experiment{
		AppID: app, Env: "prod", Name: "checkout", FlagKey: "checkout", ControlVariant: "a",
		ExpectedWeights: []experiments.VariantWeight{{Variant: "a", Weight: 50}, {Variant: "b", Weight: 50}},
		PrimaryMetric:   experiments.MetricDefinition{Name: "revenue", EventName: "till.payment.succeeded", Kind: experiments.MetricMean},
	}, appexp.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	w.exp = exp.ID
	if _, err := w.exps.Start(ctx, app, "prod", exp.ID, appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	for i, who := range []struct{ user, anon, variant string }{{ada, adaAnon, "a"}, {bob, "anon-of-bob-1", "b"}} {
		id := func(name string) string { return fmt.Sprintf("%s-%d", name, i) }
		exposure := map[string]any{"flag": "checkout", "variant": who.variant, "page": who.user}
		w.at(start.Add(time.Minute))
		visitor := appevents.Reporter{Address: "192.0.2.1"}
		if _, err := w.svc.IngestFrom(ctx, app, visitor, []events.Event{
			{EventID: id("landed"), Name: "viewed", AnonymousID: who.anon},
			{EventID: id("seen"), Name: events.ExposureEventName, AnonymousID: who.anon, Properties: exposure},
			{EventID: id("refused-visit"), Name: "ward.user.created", AnonymousID: who.anon},
		}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		w.at(start.Add(2 * time.Minute))
		if err := w.svc.ClaimIdentity(ctx, app, who.anon, who.user); err != nil {
			t.Fatal(err)
		}
		w.at(start.Add(3 * time.Minute))
		if _, err := w.svc.IngestFrom(ctx, app, appevents.Reporter{SubjectID: who.user, OrgID: "org-of-" + who.user}, []events.Event{
			{EventID: id("signed-in"), Name: "viewed", AnonymousID: who.anon, Properties: map[string]any{"nickname": "nick of " + who.user}},
			{EventID: id("refused"), Name: "ward.user.created", Properties: map[string]any{"nickname": "nick of " + who.user}},
		}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		// Signed out, with the same anonymous ID: nobody's.
		if _, err := w.svc.IngestFrom(ctx, app, visitor, []events.Event{{EventID: id("signed-out"), Name: "viewed", AnonymousID: who.anon}}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.svc.IngestPlatform(ctx, app, []events.Event{{
			EventID: "till:" + id("evt"), Env: "prod", Name: "till.payment.succeeded", SubjectID: who.user, Source: "platform:till", Value: new(float64(100 * (i + 1))),
			Properties: map[string]any{"payment_id": "pay_of_" + who.user, "currency": "usd"},
		}}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		w.report(t,
			events.Event{EventID: "invite:" + who.user, Name: "invited", SubjectID: who.user, Properties: map[string]any{"name": "name of " + who.user}, Value: new(1.0)},
			events.Event{EventID: id("wrong-field"), Name: "viewed", AnonymousID: who.user},
			events.Event{EventID: id("typo"), SubjectID: who.user, Properties: map[string]any{"by": who.user}},
		)
	}
	// Bob's events speak of Ada, and of an amount that a float cannot hold.
	w.report(t, events.Event{EventID: "friends", Name: "befriended", SubjectID: bob, Properties: map[string]any{
		"friend_id": ada, "note": "hello " + ada + "!", "amount": json.Number("12345678901234567890"), "by": map[string]any{ada: []any{ada, 1}},
	}})
	// Another app has a user with the same ID.
	if _, err := w.svc.IngestBatch(ctx, "blog", []events.Event{{EventID: "e1", Name: "read", SubjectID: ada}}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.AliasIdentity(ctx, "blog", adaAnon, ada); err != nil {
		t.Fatal(err)
	}
}

// numbers is all that mast counts of app: the series counted anew from the
// events, and what the experiment says.
func (w *world) numbers(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	if _, err := w.db.Exec(ctx, `DELETE FROM metric_rollups WHERE app_id = @app`, cask.Args{"app": app}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.Exec(ctx, `DELETE FROM job_progress WHERE job LIKE 'rollup.%'`); err != nil {
		t.Fatal(err)
	}
	rollUp(t, w.store)
	series, err := w.db.List[string](ctx, `
		SELECT concat_ws(' ', env, event_name, granularity, bucket, event_count, unique_subjects, value_sum) FROM metric_rollups
		WHERE app_id = @app ORDER BY 1`, cask.Args{"app": app})
	if err != nil {
		t.Fatal(err)
	}
	res, err := w.exps.GetResults(ctx, app, "prod", w.exp)
	if err != nil {
		t.Fatal(err)
	}
	if res.SRM.TotalExposures != 2 {
		t.Fatalf("the experiment has %d people, want Ada and Bob", res.SRM.TotalExposures)
	}
	res.ComputedAt = time.Time{}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(series, "\n") + "\n" + string(b)
}

// holding returns the rows of every table that have one of words, but for
// those of the app blog.
func (w *world) holding(t *testing.T, words ...string) []string {
	t.Helper()
	ctx := t.Context()
	tables, err := w.db.List[string](ctx, `SELECT tablename::text FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, table := range tables {
		text := "t::text"
		switch table {
		case persistence.OutboxTable:
			text = `convert_from(envelope, 'UTF8') || convert_from(decode(substring(convert_from(envelope, 'UTF8') FROM '"Payload":"([^"]*)"'), 'base64'), 'UTF8')`
		case persistence.WebhookTable:
			text = `t::text || convert_from(payload, 'UTF8')`
		}
		rows, err := w.db.List[string](ctx, `SELECT `+text+` FROM `+table+` t`)
		if err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		for _, row := range rows {
			if strings.Contains(row, "blog") {
				continue
			}
			for _, word := range words {
				if strings.Contains(row, word) {
					out = append(out, table+": "+row)
					break
				}
			}
		}
	}
	return out
}

func told(id, user string, at time.Time) events.Event {
	return events.Event{
		EventID: "ward:" + id, Env: "prod", Name: "ward.user.deleted", SubjectID: user, Source: "platform:ward", OccurredAt: at,
		Properties: map[string]any{"email_verified": true},
	}
}

func (w *world) delete(t *testing.T, id, user string, at time.Time) bool {
	t.Helper()
	deleted, err := w.svc.DeleteUser(t.Context(), app, user, told(id, user, at))
	if err != nil {
		t.Fatal(err)
	}
	return deleted
}

// Deleting a user leaves no trace of them in any table, and every number as
// it was, also while it is under way.
func TestDeletedUserLeavesNoTrace(t *testing.T) {
	w := newWorld(t, nil)
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	before := w.numbers(t)
	traces := []string{"JADA", "anon-of-ada", strings.TrimSuffix(events.ClientIDPrefix(ada, ""), ":"), strings.TrimSuffix(events.ClientIDPrefix("", adaAnon), ":")}
	if n := len(w.holding(t, traces...)); n < 15 {
		t.Fatalf("Ada is in %d rows alone, so this test shows little", n)
	}
	bobs := func() []string {
		return slices.DeleteFunc(w.holding(t, "JBOB", "anon-of-bob"), func(row string) bool { return strings.Contains(row, "JADA") || strings.Contains(row, "[DELETED") })
	}
	bobBefore := bobs()
	blog, err := w.db.Get[string](t.Context(), `SELECT string_agg(e::text, ',') || (SELECT string_agg(a::text, ',') FROM identity_aliases a WHERE app_id = 'blog') FROM events e WHERE app_id = 'blog'`)
	if err != nil {
		t.Fatal(err)
	}

	at := start.Add(time.Hour)
	w.at(at)
	if !w.delete(t, "m1", ada, at) {
		t.Fatal("Ada was deleted before")
	}
	deletion := "prod ward.user.deleted "
	compare := func(when string) {
		t.Helper()
		after := strings.Split(w.numbers(t), "\n")
		after = slices.DeleteFunc(after, func(line string) bool { return strings.HasPrefix(line, deletion) })
		if got := strings.Join(after, "\n"); got != before {
			t.Fatalf("%s the numbers are\n%s\nwant\n%s", when, got, before)
		}
	}
	compare("once deleted")
	steps := 0
	for ; ; steps++ {
		n, err := w.svc.EraseStored(t.Context(), 0)
		if err != nil {
			t.Fatal(err)
		}
		compare(fmt.Sprintf("after step %d", steps))
		if n > 0 {
			break
		}
	}
	if steps < 5 {
		t.Errorf("%d steps, too few to show that it can stop between them", steps)
	}

	if rows := w.holding(t, traces...); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
	if left := bobs(); !slices.Equal(left, bobBefore) {
		t.Errorf("Bob has\n%s\nwant\n%s", strings.Join(left, "\n"), strings.Join(bobBefore, "\n"))
	}
	blogAfter, err := w.db.Get[string](t.Context(), `SELECT string_agg(e::text, ',') || (SELECT string_agg(a::text, ',') FROM identity_aliases a WHERE app_id = 'blog') FROM events e WHERE app_id = 'blog'`)
	if err != nil || blogAfter != blog {
		t.Errorf("the other app has %s, %v, want %s", blogAfter, err, blog)
	}
	for table, want := range map[string]int{"erasures": 0, "erasure_visitors": 0, "erasure_scans": 0, "erased_identities": 2} {
		if n, err := w.db.Get[int](t.Context(), `SELECT count(*) FROM `+table); err != nil || n != want {
			t.Errorf("%s has %d rows, %v, want %d", table, n, err, want)
		}
	}
	list, _, err := w.svc.ListRecentEvents(t.Context(), app, "", "", "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range list {
		switch {
		case ev.Name == "befriended":
			b, err := json.Marshal(ev.Properties)
			if want := `{"amount":12345678901234567000,"by":{"[DELETED USER]":["[DELETED USER]",1]},"friend_id":"[DELETED USER]","note":"hello [DELETED USER]!"}`; err != nil || string(b) != want {
				t.Errorf("Bob's event = %s, %v, want %s", b, err, want)
			}
		case !strings.HasPrefix(ev.EventID, events.ErasedPrefix):
		case ev.Name == events.ExposureEventName && (len(ev.Properties) != 2 || ev.Properties["flag"] != "checkout"),
			ev.Name == "till.payment.succeeded" && (len(ev.Properties) != 1 || ev.Properties["currency"] != "usd"),
			ev.Name == "invited" && len(ev.Properties) != 0,
			ev.OrgID != "", ev.SubjectID == "" && !strings.HasPrefix(ev.AnonymousID, events.ErasedPrefix), ev.SubjectID != "" && ev.AnonymousID != "":
			t.Errorf("left of a deleted user's event: %+v", ev)
		}
	}
	amount, err := w.db.Get[string](t.Context(), `SELECT properties_json->>'amount' FROM events WHERE name = 'befriended'`)
	if err != nil || amount != "12345678901234567890" {
		t.Errorf("the amount became %s, %v", amount, err)
	}
}

// What comes late, twice or in the wrong order does not bring a deleted user
// back, and neither does a link.
func TestNothingBringsDeletedUsersBack(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	now := start.Add(time.Hour)
	w.at(now)
	erase := func() {
		t.Helper()
		if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	come := func() {
		t.Helper()
		if w.delete(t, "m1", ada, now) || w.delete(t, "m2", ada, now) { //nolint:contextcheck // The test's own.
			t.Error("Ada was deleted twice")
		}
		late := w.report(t, //nolint:contextcheck // The test's own.
			events.Event{EventID: "late", Name: "viewed", SubjectID: ada},
			events.Event{EventID: "late-anon", Name: "viewed", AnonymousID: adaAnon, OccurredAt: start},
			events.Event{EventID: "late-field", Name: "viewed", AnonymousID: ada},
			events.Event{EventID: "late-typo", SubjectID: ada, Properties: map[string]any{"by": ada}},
		)
		if late.Accepted != 0 || late.Rejected != 4 {
			t.Errorf("late events = %+v, want none taken", late)
		}
		if _, err := w.svc.IngestPlatform(ctx, app, []events.Event{{EventID: "ward:created", Env: "prod", Name: "ward.user.created", SubjectID: ada, Source: "platform:ward"}}, time.Time{}); err != nil {
			t.Errorf("an old event of ward = %v: it would come for ever", err)
		}
		if res, err := w.svc.IngestFrom(ctx, app, appevents.Reporter{SubjectID: ada}, []events.Event{{EventID: "token", Name: "viewed"}}, time.Time{}); err != nil || res.Accepted != 0 {
			t.Errorf("with an access token that lives on: %+v, %v", res, err)
		}
		for _, link := range []func(context.Context, string, string, string) error{w.svc.AliasIdentity, w.svc.ClaimIdentity} {
			if code, _ := errs.Code.From(link(ctx, app, "anon-of-ada-2", ada)); code != fault.CodeConflict {
				t.Errorf("a link to a deleted user = %q, want a conflict", code)
			}
		}
	}
	if !w.delete(t, "m1", ada, now) {
		t.Fatal("Ada was deleted before")
	}
	come()
	erase()
	come()
	if rows := w.holding(t, "JADA", "anon-of-ada"); len(rows) > 0 {
		t.Errorf("back again:\n%s", strings.Join(rows, "\n"))
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE name = 'ward.user.deleted'`); err != nil || n != 1 {
		t.Errorf("%d deletions counted, %v, want 1", n, err)
	}

	// Somebody else may use the device from the next hour on, and gets nothing
	// of hers.
	w.at(now.Add(59 * time.Minute))
	if res := w.report(t, events.Event{EventID: "soon", Name: "viewed", AnonymousID: adaAnon}); res.Accepted != 0 {
		t.Errorf("within the hour of the deletion = %+v, want nothing taken", res)
	}
	w.at(now.Add(61 * time.Minute))
	if res := w.report(t, events.Event{EventID: "next", Name: "viewed", AnonymousID: adaAnon}); res.Accepted != 1 {
		t.Errorf("the device's next visitor = %+v, want them taken", res)
	}
	if err := w.svc.ClaimIdentity(ctx, app, adaAnon, "user_01JCAR0000"); err != nil {
		t.Fatal(err)
	}
	w.at(now.Add(62 * time.Minute))
	if !w.delete(t, "m3", "user_01JCAR0000", now.Add(62*time.Minute)) {
		t.Error("the next user was not deleted")
	}
	erase()
	if rows := w.holding(t, "JCAR", "anon-of-ada"); len(rows) > 0 {
		t.Errorf("the next user is still there:\n%s", strings.Join(rows, "\n"))
	}
	counted, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE name = 'viewed' AND subject_id LIKE 'erased:%'`)
	if err != nil || counted != 3 {
		t.Errorf("%d views of deleted users, %v, want Ada's 2 and the next user's 1", counted, err)
	}

	// An event that an older mast stored before it knew of this counts once.
	old := told("m4", bob, now)
	old.AppID, old.ReceivedAt = app, now
	insert(t, w.store, old)
	w.delete(t, "m4", bob, now)
	erase()
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE name = 'ward.user.deleted'`); err != nil || n != 3 {
		t.Errorf("%d deletions counted, %v, want 3", n, err)
	}
}

// Two users deleted at once who had the same device keep to their own time on
// it.
func TestDeletedUsersOfOneDevice(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(-12 * time.Hour)
	for i, user := range []string{"user_01JONE0000", "user_01JTWO0000"} {
		w.at(now.Add(time.Duration(3*i) * time.Hour))
		w.report(t, events.Event{EventID: "visit-" + user, Name: "viewed", AnonymousID: "shared-device"})
		w.at(now.Add(time.Duration(3*i)*time.Hour + time.Minute))
		if err := w.svc.ClaimIdentity(ctx, app, "shared-device", user); err != nil {
			t.Fatal(err)
		}
		w.report(t, events.Event{EventID: "in-" + user, Name: "viewed", SubjectID: user})
		// Signed out again: nobody's, who counts apart from either.
		w.at(now.Add(time.Duration(3*i)*time.Hour + 90*time.Second))
		if _, err := w.svc.IngestFrom(ctx, app, appevents.Reporter{Address: "192.0.2.1"}, []events.Event{{EventID: "out-" + user, Name: "viewed", AnonymousID: "shared-device"}}, time.Time{}); err != nil {
			t.Fatal(err)
		}
		w.at(now.Add(time.Duration(3*i)*time.Hour + 2*time.Minute))
		w.delete(t, "gone-"+user, user, now)
	}
	// people is how many viewed anything that day, and how often.
	people := func() string {
		t.Helper()
		if _, err := w.db.Exec(ctx, `DELETE FROM job_progress`); err != nil {
			t.Fatal(err)
		}
		rollUp(t, w.store) //nolint:contextcheck // The test's own.
		n, err := w.db.Get[string](ctx, `SELECT unique_subjects || ' ' || event_count FROM metric_rollups WHERE event_name = 'viewed' AND granularity = 'day'`)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := people(); got != "4 6" {
		t.Errorf("people and views once deleted = %s, want 4 6", got)
	}
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := people(); got != "4 6" {
		t.Errorf("people and views once erased = %s, want 4 6", got)
	}
	subjects, err := w.db.List[int](ctx, `SELECT count(*) FROM events WHERE name = 'viewed' AND subject_id <> '' GROUP BY subject_id`)
	if err != nil || !slices.Equal(subjects, []int{2, 2}) {
		t.Errorf("views by user = %v, %v, want 2 of each", subjects, err)
	}
	if rows := w.holding(t, "JONE", "JTWO", "shared-device"); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
}

// Events of a user that arrive while they are deleted are deleted too or not
// taken, however the two meet, and two masts may do the work at once.
func TestDeletionMeetsIngest(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	users := make([]string, 8)
	for i := range users {
		users[i] = fmt.Sprintf("user_01JRACE%04d", i)
	}
	var group sync.WaitGroup
	fail := make(chan error, 100)
	for i, user := range users {
		group.Go(func() {
			for n := range 20 {
				if _, err := w.svc.IngestBatch(ctx, app, []events.Event{
					{EventID: fmt.Sprintf("r%d-%d", i, n), Name: "viewed", SubjectID: user},
					{EventID: fmt.Sprintf("a%d-%d", i, n), Name: "viewed", AnonymousID: "dev-" + user},
				}, time.Time{}); err != nil {
					fail <- err
				}
				if err := w.svc.AliasIdentity(ctx, app, "dev-"+user, user); err != nil {
					if code, _ := errs.Code.From(err); code != fault.CodeConflict {
						fail <- err
					}
				}
			}
		})
		group.Go(func() {
			time.Sleep(time.Duration(i) * 5 * time.Millisecond)
			if _, err := w.svc.DeleteUser(ctx, app, user, told("race-"+user, user, time.Now())); err != nil {
				fail <- err
			}
			if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
				fail <- err
			}
		})
	}
	group.Wait()
	close(fail)
	for err := range fail {
		t.Error(err)
	}
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	// What an anonymous ID did after the deletion is of a visitor again.
	rows, err := w.db.List[string](ctx, `SELECT e::text FROM events e WHERE e::text LIKE '%JRACE%' AND NOT (subject_id = '' AND anonymous_id LIKE 'dev-%')`)
	if err != nil || len(rows) > 0 {
		t.Errorf("still there: %v, %v", rows, err)
	}
	for _, table := range []string{"identity_aliases", "erasures", "erasure_scans"} {
		if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM `+table); err != nil || n != 0 {
			t.Errorf("%s has %d rows, %v, want none", table, n, err)
		}
	}
}

// flaky is an archive whose nth write fails.
type flaky struct {
	archive.Dir
	fail   int
	writes int
}

func (f *flaky) PutObject(ctx context.Context, key, typ string, r io.Reader, size int64) error {
	if f.writes++; f.writes == f.fail {
		return errors.New("the bucket is away")
	}
	return f.Dir.PutObject(ctx, key, typ, r, size)
}

// Deleted users go from the archive too, in one go for all of them, which
// ends anywhere and goes on.
func TestDeletedUsersLeaveTheArchive(t *testing.T) {
	objects := &flaky{Dir: archive.Dir(t.TempDir())}
	w := newWorld(t, objects)
	ctx := t.Context()
	start := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	if _, err := w.exps.Conclude(ctx, app, "prod", w.exp, "a", "", appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	w.at(now)
	rollUp(t, w.store)
	total, err := w.svc.ArchiveBefore(ctx, now.Add(-24*time.Hour), 3)
	if err != nil || total < 15 {
		t.Fatalf("archived %d, %v", total, err)
	}
	archived := func() (lines []string) {
		t.Helper()
		for key, err := range objects.ListObjects(ctx, "events/", "") { //nolint:contextcheck // The test's own.
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, readObject(t, objects, key)...)
		}
		return lines
	}
	naming := func(words ...string) (n int) {
		t.Helper()
		for _, line := range archived() {
			if !strings.Contains(line, `"AppID":"blog"`) && slices.ContainsFunc(words, func(w string) bool { return strings.Contains(line, w) }) {
				n++
			}
		}
		return n
	}
	if naming("JADA") == 0 || naming("JBOB") == 0 {
		t.Fatal("neither is archived, so this test shows nothing")
	}

	w.delete(t, "m1", ada, now)
	if n, err := w.svc.EraseArchived(ctx, 0, time.Minute); err != nil || n != 0 {
		t.Errorf("before PostgreSQL is done: %d, %v, want it to wait", n, err)
	}
	if n, err := w.svc.EraseStored(ctx, time.Minute); err != nil || n != 1 {
		t.Fatalf("EraseStored = %d, %v", n, err)
	}
	if n := len(w.holding(t, "JADA")); n == 0 {
		t.Error("the ID is forgotten before the archive is done")
	}
	// One object that cannot be written does not keep her in the others, but
	// she is not done with until the next time.
	stood := naming("JADA", "anon-of-ada")
	objects.fail = objects.writes + 2
	told := 0
	w.svc.Unreadable = func(context.Context, string, error) { told++ }
	if n, err := w.svc.EraseArchived(ctx, 24*time.Hour, time.Minute); err == nil || n != 0 || told != 1 {
		t.Fatalf("with a write that fails: %d done, %v, told %d times", n, err, told)
	}
	if left := naming("JADA", "anon-of-ada"); left == 0 || left > 3 || left >= stood {
		t.Fatalf("Ada was in %d events and is in %d, want one object's", stood, left)
	}
	if status, err := w.svc.ErasureStatus(ctx, app); err != nil || len(status) != 1 || status[0].Stage != appevents.StageStored {
		t.Fatalf("status = %+v, %v, want her to wait for the archive", status, err)
	}
	if n, err := w.svc.EraseArchived(ctx, 24*time.Hour, time.Minute); err != nil || n != 0 || naming("JADA", "anon-of-ada") == 0 {
		t.Fatalf("within the day: %d, %v, want nothing tried", n, err)
	}
	w.at(now.Add(25 * time.Hour))
	if n, err := w.svc.EraseArchived(ctx, 24*time.Hour, 0); err != nil || n != 0 {
		t.Fatalf("the first object of the next day: %d, %v", n, err)
	}
	// Bob is deleted meanwhile, and waits for the next time.
	w.delete(t, "m2", bob, now)
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	done := 0
	for range 50 {
		n, err := w.svc.EraseArchived(ctx, 24*time.Hour, 0)
		if err != nil {
			t.Fatal(err)
		}
		done += n
	}
	if done != 1 || naming("JADA", "anon-of-ada") != 0 || naming("JBOB") == 0 {
		t.Errorf("%d done, Ada in %d and Bob in %d; want 1, none and some", done, naming("JADA", "anon-of-ada"), naming("JBOB"))
	}
	w.at(now.Add(50 * time.Hour))
	if n, err := w.svc.EraseArchived(ctx, 24*time.Hour, time.Minute); err != nil || n != 1 || naming("JBOB", "anon-of-bob") != 0 {
		t.Errorf("a day later: %d, %v, and Bob in %d; want him gone", n, err, naming("JBOB", "anon-of-bob"))
	}
	if n := len(archived()); n != total {
		t.Errorf("the archive has %d events, had %d", n, total)
	}
	if rows := w.holding(t, "JADA", "JBOB", "anon-of"); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
}

// slowArchive tells when it is about to write.
type slowArchive struct {
	archive.Dir
	before func()
}

func (a slowArchive) PutObject(ctx context.Context, key, typ string, r io.Reader, size int64) error {
	a.before()
	return a.Dir.PutObject(ctx, key, typ, r, size)
}

// listing is a store that tells when it has listed events to archive.
type listing struct {
	*persistence.EventStore
	after func()
}

func (s listing) ListArchiveBatch(ctx context.Context, before time.Time, after events.Event, limit int) ([]events.Event, error) {
	batch, err := s.EventStore.ListArchiveBatch(ctx, before, after, limit)
	s.after()
	return batch, err
}

// Events of a user deleted after they were listed go to the archive as they
// are by then, once.
func TestArchiveTakesEventsAsTheyAre(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	old := now.Add(-72 * time.Hour)
	dir := archive.Dir(t.TempDir())
	w := newWorld(t, dir)
	for i, user := range []string{ada, bob} {
		ev := arrived(fmt.Sprintf("e%d", i), user, old)
		ev.ReceivedAt = old
		if user == bob {
			ev.Properties = map[string]any{"friend_id": ada}
		}
		insert(t, w.store, ev)
	}
	rollUp(t, w.store)
	var once sync.Once
	svc := appevents.New(listing{w.store, func() {
		once.Do(func() {
			w.delete(t, "m1", ada, now) //nolint:contextcheck // The test's own.
			if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
				t.Error(err)
			}
		})
	}}, dir, nil, nil, memory.IDs("ev"), nil)
	for range 2 {
		if _, err := svc.ArchiveBefore(ctx, now.Add(-24*time.Hour), 10); err != nil {
			t.Fatal(err)
		}
	}
	var lines []string
	for key, err := range dir.ListObjects(ctx, "events/", "") {
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, readObject(t, dir, key)...)
	}
	if all := strings.Join(lines, "\n"); len(lines) != 2 || strings.Contains(all, ada) || !strings.Contains(all, bob) || !strings.Contains(all, `"friend_id":"[DELETED USER]"`) {
		t.Errorf("archived\n%s\nwant Bob's event and that of a deleted user", all)
	}
}

// A user deleted while their events move to the archive is not in it twice,
// and gone from it in the end.
func TestDeletionMeetsArchive(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	dir := archive.Dir(t.TempDir())
	var w *world
	once := sync.Once{}
	erased := make(chan error, 1)
	w = newWorld(t, slowArchive{dir, func() {
		once.Do(func() {
			w.delete(t, "m1", ada, now) //nolint:contextcheck // The test's own.
			go func() {
				_, err := w.svc.EraseStored(ctx, time.Minute)
				erased <- err
			}()
			// It waits for the events of the first object, or is past them.
			waitsForLock(ctx, t, w.db, erased)
		})
	}})
	w.at(now)
	old := now.Add(-72 * time.Hour)
	for i := range 9 {
		ev := arrived(fmt.Sprintf("e%d", i), ada, old.Add(time.Duration(i)*time.Second))
		ev.ReceivedAt = ev.OccurredAt
		insert(t, w.store, ev)
	}
	rollUp(t, w.store)
	if _, err := w.svc.ArchiveBefore(ctx, now.Add(-24*time.Hour), 3); err != nil {
		t.Fatal(err)
	}
	if err := <-erased; err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.ArchiveBefore(ctx, now.Add(-24*time.Hour), 3); err != nil {
		t.Fatal(err)
	}
	if n, err := w.svc.EraseArchived(ctx, 0, time.Minute); err != nil || n != 1 {
		t.Fatalf("EraseArchived = %d, %v", n, err)
	}
	seen, subjects := map[string]int{}, map[string]int{}
	for key, err := range dir.ListObjects(ctx, "events/", "") {
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range readObject(t, dir, key) {
			var ev events.Event
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatal(err)
			}
			seen[ev.EventID]++
			subjects[ev.SubjectID]++
		}
	}
	if len(seen) != 9 || len(subjects) != 1 || subjects[ada] != 0 {
		t.Errorf("archived %v of %v, want 9 events of one nobody", seen, subjects)
	}
}
