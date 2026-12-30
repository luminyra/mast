//go:build integration

package persistence_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// What mast keeps of a deleted ID says that it was deleted, and has no time,
// transaction or place in common with the events.
func TestDigestsLeadToNoEvents(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-5 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	for i, user := range []string{bob, ada} {
		at := start.Add(time.Duration(i+1)*time.Hour + 7*time.Minute + 123456*time.Microsecond)
		w.at(at)
		w.delete(t, "m-"+user, user, at)
		if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.svc.ForgetErased(ctx); err != nil {
		t.Fatal(err)
	}
	gone, _, err := w.store.ErasedIdentities(ctx, app, []string{ada, bob}, nil)
	if err != nil || !gone[ada] || !gone[bob] {
		t.Fatalf("deleted = %v, %v", gone, err)
	}
	type kept struct {
		Digest string `db:"digest"`
		Until  string `db:"until"`
		Mixed  bool   `db:"mixed"`
		Tx     string `db:"tx"`
	}
	rows, err := w.db.List[kept](ctx, `SELECT digest, COALESCE(until::text, '') AS until, mixed, xmin::text AS tx FROM erased_identities ORDER BY ctid`)
	if err != nil || len(rows) != 4 {
		t.Fatalf("%d digests, %v, want those of two users and two anonymous IDs", len(rows), err)
	}
	users := 0
	for _, r := range rows {
		if r.Until == "" {
			users++
		}
		if !r.Mixed || r.Tx != rows[0].Tx {
			t.Errorf("a digest was written apart from the others: %+v", rows)
		}
	}
	if users != 2 {
		t.Errorf("%d digests without a time, want the users'", users)
	}
	if !slices.IsSortedFunc(rows, func(a, b kept) int { return strings.Compare(a.Digest, b.Digest) }) {
		t.Errorf("the digests lie in the order of the deletions: %+v", rows)
	}
	for what, query := range map[string]string{
		"a time that an event has too":  `SELECT count(*) FROM erased_identities x JOIN events e ON x.until IN (e.received_at, e.occurred_at)`,
		"a transaction that wrote more": `SELECT count(*) FROM events WHERE xmin::text IN (SELECT xmin::text FROM erased_identities)`,
		"a digest somewhere else":       `SELECT count(*) FROM events e JOIN erased_identities x ON e::text LIKE '%' || x.digest || '%'`,
		"the deletion's event under the subject of others": `
			SELECT count(*) FROM events d JOIN events e ON e.subject_id = d.subject_id AND e.event_id <> d.event_id WHERE d.name = 'ward.user.deleted'`,
	} {
		if n, err := w.db.Get[int](ctx, query); err != nil || n != 0 {
			t.Errorf("%s: %d, %v", what, n, err)
		}
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(DISTINCT subject_id) FROM events WHERE name = 'ward.user.deleted' AND subject_id LIKE 'erased:%'`); err != nil || n != 2 {
		t.Errorf("deletions under %d subjects, %v, want 2", n, err)
	}

	// Once nothing can be late any more, the anonymous IDs are forgotten.
	w.at(start.Add(32 * 24 * time.Hour))
	if err := w.svc.ForgetErased(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM erased_identities`); err != nil || n != 2 {
		t.Errorf("%d digests a month later, %v, want the users'", n, err)
	}
}

// An anonymous ID that was never linked goes with the only user who had it,
// and stays when it may be somebody else's.
func TestUnlinkedAnonymousIDs(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-5 * time.Hour).Truncate(time.Hour)
	w.at(start)
	w.report(t,
		events.Event{EventID: "a1", Name: "viewed", AnonymousID: "phone-of-ada"},
		events.Event{EventID: "a2", Name: "viewed", AnonymousID: "phone-of-ada", SubjectID: ada},
		events.Event{EventID: "s1", Name: "viewed", AnonymousID: "family-tablet"},
		events.Event{EventID: "s2", Name: "viewed", AnonymousID: "family-tablet", SubjectID: ada},
		events.Event{EventID: "s3", Name: "viewed", AnonymousID: "family-tablet", SubjectID: bob},
		events.Event{EventID: "l2", Name: "viewed", AnonymousID: "phone-of-bob", SubjectID: ada},
		events.Event{EventID: "b2", Name: "viewed", AnonymousID: bob, SubjectID: ada},
	)
	if err := w.svc.AliasIdentity(ctx, app, "phone-of-bob", bob); err != nil {
		t.Fatal(err)
	}
	w.at(start.Add(time.Minute))
	w.report(t, events.Event{EventID: "b3", Name: "viewed", SubjectID: bob})
	w.at(start.Add(90 * time.Minute))
	w.delete(t, "m1", ada, start)
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if rows := w.holding(t, "JADA", "phone-of-ada"); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
	left, err := w.db.List[string](ctx, `SELECT event_id FROM events WHERE event_id NOT LIKE 'erased:%' ORDER BY 1`)
	if err != nil || !slices.Equal(left, []string{"b3", "s1", "s3"}) {
		t.Errorf("untouched = %v, %v, want Bob's and the visit on the shared device", left, err)
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE subject_id = '' AND anonymous_id LIKE 'erased:%'`); err != nil || n != 1 {
		t.Errorf("%d visits of an erased anonymous ID, %v, want 1", n, err)
	}
	if res := w.report(t, events.Event{EventID: "late", Name: "viewed", AnonymousID: "phone-of-ada", OccurredAt: start}); res.Accepted != 0 {
		t.Errorf("a late visit = %+v, want it not taken", res)
	}
	if res := w.report(t, events.Event{EventID: "late-2", Name: "viewed", AnonymousID: "family-tablet", OccurredAt: start}); res.Accepted != 1 {
		t.Errorf("a late visit on the shared device = %+v, want it taken", res)
	}
}

// What waits to be sent goes when it is of a deleted user. Another's on the
// same device stays, and one that mentions the user goes on without them.
func TestWaitingMessagesOfADevice(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-5 * time.Hour).Truncate(time.Hour)
	const tablet = "family-tablet"
	visit := func(at time.Duration, id string) {
		t.Helper()
		w.at(start.Add(at))
		if _, err := w.svc.IngestFrom(ctx, app, appevents.Reporter{Address: "192.0.2.1"}, []events.Event{ //nolint:contextcheck // The test's own.
			{EventID: id, Name: "viewed", AnonymousID: tablet},
			{EventID: "bad-" + id, Name: "ward.user.created", AnonymousID: tablet},
		}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	visit(0, "visit-1")
	w.at(start.Add(time.Minute))
	if err := w.svc.ClaimIdentity(ctx, app, tablet, ada); err != nil {
		t.Fatal(err)
	}
	w.report(t,
		events.Event{EventID: "of-ada", Name: "viewed", AnonymousID: tablet, SubjectID: ada},
		events.Event{EventID: "of-bob", Name: "viewed", AnonymousID: tablet, SubjectID: bob},
		events.Event{EventID: "on-ada", Name: "viewed", SubjectID: bob, Properties: map[string]any{"friend_id": ada, "note": "hello " + ada, "amount": 1.5}},
	)
	w.at(start.Add(2 * time.Minute))
	w.delete(t, "m1", ada, start)
	visit(2*time.Hour, "visit-2")
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{
		"the outbox":   `SELECT convert_from(decode(substring(convert_from(envelope, 'UTF8') FROM '"Payload":"([^"]*)"'), 'base64'), 'UTF8') FROM ` + persistence.OutboxTable + ` ORDER BY seq`,
		"the webhooks": `SELECT convert_from(payload, 'UTF8') FROM ` + persistence.WebhookTable + ` ORDER BY seq`,
	}
	for where, query := range bodies {
		rows, err := w.db.List[string](ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(rows, "\n")
		if len(rows) != 4 || !strings.Contains(all, "of-bob") || !strings.Contains(all, "visit-2") || !strings.Contains(all, "ward.user.deleted") {
			t.Errorf("%s has\n%s\nwant Bob's two, the later visit and the deletion", where, all)
		}
		if strings.Contains(all, ada) || !strings.Contains(all, `"amount":1.5,"friend_id":"[DELETED USER]","note":"hello [DELETED USER]"`) {
			t.Errorf("%s has Ada, or not Bob's event about her:\n%s", where, all)
		}
	}
	rejected, err := w.db.List[string](ctx, `SELECT event_id FROM ingest_errors`)
	if err != nil || len(rejected) != 1 || !strings.HasSuffix(rejected[0], ":bad-visit-2") {
		t.Errorf("rejected events left = %v, %v, want the later visit's", rejected, err)
	}
}

// inserting is a store that tells when it is about to store events.
type inserting struct {
	*persistence.EventStore
	before func()
}

func (s inserting) InsertEvents(ctx context.Context, batch []events.Event) ([]events.Event, error) {
	s.before()
	return s.EventStore.InsertEvents(ctx, batch)
}

// A user cannot be deleted between the check whether they were and the storing
// of their events: those would stay.
func TestDeletionWaitsForEventsBeingStored(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	erased := make(chan error, 1)
	var once sync.Once
	waited := false
	svc := appevents.New(inserting{w.store, func() {
		once.Do(func() {
			go func() {
				_, err := w.svc.DeleteUser(ctx, app, ada, told("m1", ada, time.Now()))
				if err == nil {
					_, err = w.svc.EraseStored(ctx, time.Minute)
				}
				erased <- err
			}()
			waited = waitsForLock(ctx, t, w.db, erased)
		})
	}}, nil, nil, nil, memory.IDs("ev"), nil)
	if _, err := svc.IngestBatch(ctx, app, []events.Event{{EventID: "e1", Name: "viewed", SubjectID: ada}}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := <-erased; err != nil {
		t.Fatal(err)
	}
	if !waited {
		t.Error("the deletion did not wait")
	}
	if rows := w.holding(t, "JADA"); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
}

// between is a reader that does something after it read the exposures.
type between struct {
	*persistence.EventStore
	do func()
}

func (r between) ListExposures(ctx context.Context, appID, env, flag string, start, end time.Time) ([]experiments.Exposure, error) {
	out, err := r.EventStore.ListExposures(ctx, appID, env, flag, start, end)
	r.do()
	return out, err
}

// An experiment that ends just as one of its people is deleted has them in its
// results as one person.
func TestExperimentEndsAsAUserIsDeleted(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	w.at(start.Add(time.Hour))
	want, err := w.exps.GetResults(ctx, app, "prod", w.exp)
	if err != nil {
		t.Fatal(err)
	}
	store := persistence.NewExperimentStore(w.db)
	exps := appexp.New(store, between{w.store, func() {
		w.delete(t, "m1", ada, start.Add(time.Hour)) //nolint:contextcheck // The test's own.
		if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
			t.Error(err)
		}
	}}, nil, nil, memory.IDs("exp"))
	exps.SetClock(func() time.Time { return start.Add(time.Hour) })
	if _, err := exps.Conclude(ctx, app, "prod", w.exp, "a", "", appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	got, err := w.exps.GetResults(ctx, app, "prod", w.exp)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("results = %+v\nwant %+v", got, want)
	}
}

// Somebody pauses an experiment while its results are worked out: they are
// worked out once more.
func TestExperimentChangesAsItEnds(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	w.live(t, start)
	w.at(start.Add(time.Hour))
	reads, always := 0, false
	exps := appexp.New(persistence.NewExperimentStore(w.db), between{w.store, func() {
		reads++
		w.at(start.Add(time.Hour + time.Duration(reads)*time.Second))
		change := w.exps.Pause
		if reads%2 == 0 {
			change = w.exps.Start
		}
		if always || reads == 1 {
			if _, err := change(ctx, app, "prod", w.exp, appexp.Actor{}); err != nil {
				t.Error(err)
			}
		}
	}}, nil, nil, memory.IDs("exp"))
	always = true
	if _, err := exps.Conclude(ctx, app, "prod", w.exp, "a", "", appexp.Actor{}); err == nil || reads != 3 {
		t.Errorf("changed each time: %v after %d times, want a conflict after 3", err, reads)
	}
	reads, always = 1, false
	if exp, err := exps.Conclude(ctx, app, "prod", w.exp, "a", "", appexp.Actor{}); err != nil || exp.State != experiments.StateConcluded {
		t.Errorf("Conclude = %+v, %v", exp, err)
	}
}

// An event of ward's that cannot be stored deletes the user all the same.
func TestDeletionWithAnEventThatCannotBeStored(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	w.live(t, time.Now().UTC().Add(-3*time.Hour).Truncate(time.Hour))
	w.at(time.Now().UTC())
	if !w.delete(t, strings.Repeat("m", 300), ada, time.Now()) || !w.delete(t, "m\x00", bob, time.Now()) {
		t.Fatal("not deleted")
	}
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	if rows := w.holding(t, "JADA", "JBOB", "anon-of"); len(rows) > 0 {
		t.Errorf("still there:\n%s", strings.Join(rows, "\n"))
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE name = 'ward.user.deleted'`); err != nil || n != 2 {
		t.Errorf("%d deletions counted, %v, want 2", n, err)
	}
	bad := told("m3", "user_01JCAR0000", time.Now())
	bad.Env = strings.Repeat("e", 100)
	if ok, err := w.svc.DeleteUser(ctx, app, "user_01JCAR0000", bad); err != nil || !ok {
		t.Errorf("with an environment that cannot be stored: %v, %v", ok, err)
	}
}

// broken is an archive with an object that cannot be read at all.
type broken struct {
	archive.Dir
	key string
}

func (b broken) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	if key == b.key {
		return nil, os.ErrPermission
	}
	return b.Dir.GetObject(ctx, key)
}

// Objects that cannot be read keep a deletion open, not the rest of the
// archive from being gone through. What is not mast's is left alone.
func TestArchiveWithBrokenObjects(t *testing.T) {
	dir := archive.Dir(t.TempDir())
	prefix := "events/" + app + "/dt=2026-01-0"
	objects := broken{dir, prefix + "4/a.jsonl.gz"}
	w := newWorld(t, objects)
	ctx := t.Context()
	now := time.Now().UTC()
	w.at(now)
	ev := arrived("e1", ada, now.Add(-72*time.Hour))
	insert(t, w.store, ev)
	rollUp(t, w.store)
	if n, err := w.svc.ArchiveBefore(ctx, now.Add(-24*time.Hour), 10); err != nil || n != 1 {
		t.Fatalf("archived %d, %v", n, err)
	}
	var good string
	for key, err := range dir.ListObjects(ctx, "events/", "") {
		if err != nil {
			t.Fatal(err)
		}
		good = key
	}
	put := func(key, body string) {
		t.Helper()
		path := filepath.Join(string(dir), key)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(prefix+"1/a.jsonl.gz", "not gzip")
	put(prefix+"2/README.txt", "of "+ada)
	put(prefix+"4/a.jsonl.gz", "")
	var unreadable []string
	w.svc.Unreadable = func(_ context.Context, key string, _ error) { unreadable = append(unreadable, key) }
	w.delete(t, "m1", ada, now)
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	// Also when each run is out of time after one object.
	var last error
	for range 5 {
		n, err := w.svc.EraseArchived(ctx, 24*time.Hour, 0)
		if n != 0 {
			t.Error("the user counts as done")
		}
		if err != nil {
			last = err
		}
	}
	if last == nil || !strings.Contains(last.Error(), "2 objects") || len(unreadable) != 2 {
		t.Errorf("%v, and told of %v", last, unreadable)
	}
	if line := strings.Join(readObject(t, dir, good), "\n"); strings.Contains(line, ada) {
		t.Errorf("the good object has %s", line)
	}
	if status, err := w.svc.ErasureStatus(ctx, app); err != nil || len(status) != 1 {
		t.Errorf("status = %v, %v, want the user", status, err)
	}

	// An operator deletes what is broken.
	for _, key := range unreadable {
		if err := os.Remove(filepath.Join(string(dir), key)); err != nil {
			t.Fatal(err)
		}
	}
	w.at(now.Add(25 * time.Hour))
	if n, err := w.svc.EraseArchived(ctx, 24*time.Hour, time.Minute); err != nil || n != 1 {
		t.Errorf("a day later: %d, %v", n, err)
	}
	if rows := w.holding(t, "JADA"); len(rows) > 0 {
		t.Errorf("still there: %v", rows)
	}
}

// The sign-up is apart from what a deleted user did, for their ID says when it
// was, unless an experiment that is under way counts it.
func TestSignUpIsApart(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	start := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Hour)
	w.at(start)
	begin := func(env string, primary string, guardrails ...experiments.MetricDefinition) string {
		t.Helper()
		exp, err := w.exps.Create(ctx, experiments.Experiment{
			AppID: app, Env: env, Name: "checkout", FlagKey: "checkout", ControlVariant: "a",
			ExpectedWeights:  []experiments.VariantWeight{{Variant: "a", Weight: 50}, {Variant: "b", Weight: 50}},
			PrimaryMetric:    experiments.MetricDefinition{Name: "m", EventName: primary, Kind: experiments.MetricConversion},
			GuardrailMetrics: guardrails,
		}, appexp.Actor{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.exps.Start(ctx, app, env, exp.ID, appexp.Actor{}); err != nil {
			t.Fatal(err)
		}
		return exp.ID
	}
	begin("other", "viewed")
	begin("measured", events.UserCreated)
	begin("guarded", "viewed", experiments.MetricDefinition{Name: "g", EventName: events.UserCreated, Kind: experiments.MetricConversion})
	over := begin("over", events.UserCreated)
	for i, env := range []string{"prod", "other", "measured", "guarded", "over"} {
		w.at(start.Add(time.Minute))
		if _, err := w.svc.IngestPlatform(ctx, app, []events.Event{
			{EventID: fmt.Sprintf("ward:c%d", i), Env: env, Name: events.UserCreated, SubjectID: ada, Source: "platform:ward"},
			{EventID: fmt.Sprintf("early%d", i), Env: env, Name: events.UserCreated, SubjectID: ada, Source: "platform:ward", OccurredAt: start.Add(-time.Hour)},
			{EventID: fmt.Sprintf("v%d", i), Env: env, Name: "viewed", SubjectID: ada, Source: "platform:ward"},
		}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	w.at(start.Add(time.Hour))
	if _, err := w.exps.Conclude(ctx, app, "over", over, "a", "", appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	w.delete(t, "m1", ada, start)
	if _, err := w.svc.EraseStored(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	// How many sign-ups of each environment have the subject of the views.
	together, err := w.db.List[string](ctx, `
		SELECT env || ' ' || count(*) FROM events WHERE name = @name AND subject_id = (SELECT max(subject_id) FROM events WHERE name = 'viewed')
		GROUP BY env ORDER BY env`, cask.Args{"name": events.UserCreated})
	if err != nil || !slices.Equal(together, []string{"guarded 1", "measured 1"}) {
		t.Errorf("sign-ups with the user's other events = %v, %v, want those that an experiment counts", together, err)
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(DISTINCT subject_id) FROM events`); err != nil || n != 10 {
		t.Errorf("%d subjects, %v, want one for the user, 8 sign-ups and the deletion", n, err)
	}
}

// An anonymous ID longer than an index can hold, of before there was a limit,
// goes with its user like any other.
func TestDeletionWithALongAnonymousID(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	random := make([]byte, 6000) // which PostgreSQL cannot compress
	_, _ = rand.Read(random)
	long := base64.StdEncoding.EncodeToString(random)
	insert(t, w.store,
		events.Event{EventID: "1", AppID: app, Env: "prod", Name: "viewed", SubjectID: ada, AnonymousID: long, OccurredAt: at, ReceivedAt: at},
		events.Event{EventID: "2", AppID: app, Env: "prod", Name: "viewed", AnonymousID: long, OccurredAt: at, ReceivedAt: at},
	)
	w.at(at.Add(time.Minute))
	w.delete(t, "m1", ada, at.Add(time.Minute))
	if n, err := w.svc.EraseStored(ctx, time.Minute); err != nil || n != 1 {
		t.Fatalf("EraseStored = %d, %v", n, err)
	}
	if n, err := w.db.Get[int](ctx, `SELECT count(*) FROM events WHERE anonymous_id = @long OR subject_id = @user`, cask.Args{"long": long, "user": ada}); err != nil || n != 0 {
		t.Errorf("%d events still have the user, %v", n, err)
	}
}

// An app whose deletions fail does not hold up those of the others, in
// PostgreSQL and in the archive, and its own go on once they can.
func TestDeletionsOfOtherAppsGoOn(t *testing.T) {
	w := newWorld(t, archive.Dir(t.TempDir()))
	ctx := t.Context()
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	for i, of := range []string{"bad", app} { // The bad one's turn comes first.
		insert(t, w.store, events.Event{EventID: "1", AppID: of, Env: "prod", Name: "viewed", SubjectID: ada, OccurredAt: at, ReceivedAt: at})
		w.at(at.Add(time.Duration(i+1) * time.Minute))
		if _, err := w.svc.EraseUser(ctx, of, ada); err != nil {
			t.Fatal(err)
		}
	}
	left := func(stage string) string {
		t.Helper()
		apps, err := w.store.ErasureApps(ctx, stage)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(apps, " ")
	}
	refuse(t, w.db, "erasure_scans", "NEW.app_id = 'bad'")
	if n, err := w.svc.EraseStored(ctx, time.Minute); n != 1 || err == nil || !strings.Contains(err.Error(), "deleted users of bad") {
		t.Errorf("EraseStored = %d, %v, want 1 and the app that failed", n, err)
	}
	if a, b := left(appevents.StageWaiting), left(appevents.StageStored); a != "bad" || b != app {
		t.Errorf("waiting are %q and done %q", a, b)
	}

	exec(t, w.db, `DROP TRIGGER refuse ON erasure_scans`)
	if n, err := w.svc.EraseStored(ctx, time.Minute); n != 1 || err != nil {
		t.Errorf("EraseStored = %d, %v once it can", n, err)
	}
	refuse(t, w.db, "erasure_scans", "NEW.app_id = 'bad'")
	if n, err := w.svc.EraseArchived(ctx, 0, time.Minute); n != 1 || err == nil {
		t.Errorf("EraseArchived = %d, %v, want 1 and an error", n, err)
	}
	if a := left(appevents.StageStored); a != "bad" {
		t.Errorf("%q wait for the archive, want the app that failed", a)
	}
}
