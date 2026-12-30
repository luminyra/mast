package events_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/mast/event"
	appevents "github.com/luminyra/mast/internal/application/events"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// forgetful fails the first deletion.
type forgetful struct {
	*memory.Events
	failed bool
}

type brokenID struct{}

func (brokenID) Next() (string, error) { return "", errors.New("no lease") }

func (s *forgetful) DeleteArchivedEvents(ctx context.Context, app string, ids []string) error {
	if !s.failed {
		s.failed = true
		return errors.New("connection lost")
	}
	return s.Events.DeleteArchivedEvents(ctx, app, ids)
}

type memArchive struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (a *memArchive) PutObject(_ context.Context, key, _ string, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.objects == nil {
		a.objects = map[string][]byte{}
	}
	a.objects[key] = b
	return nil
}

func (a *memArchive) ListObjects(_ context.Context, prefix, after string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		a.mu.Lock()
		keys := slices.Sorted(maps.Keys(a.objects))
		a.mu.Unlock()
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) && key > after && !yield(key, nil) {
				return
			}
		}
	}
}

func (a *memArchive) DeleteObject(_ context.Context, key string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.objects, key)
	return nil
}

func (a *memArchive) GetObject(_ context.Context, key string) (io.ReadCloser, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return io.NopCloser(bytes.NewReader(a.objects[key])), nil
}

func TestIngestSchemaAliasAndArchive(t *testing.T) {
	ctx := context.Background()
	store := memory.NewEvents()
	arch := &memArchive{}
	svc := appevents.New(store, arch, nil, nil, memory.IDs("ev"), nil)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	svc.SetClock(func() time.Time { return now })

	_, err := svc.RegisterSchema(ctx, domain.Schema{
		AppID:  "app1",
		Name:   "order.paid",
		Strict: true,
		Fields: []domain.Field{
			{Name: "plan", Type: domain.FieldString, Required: true},
			{Name: "secret", Type: domain.FieldString},
		},
	}, appevents.Actor{})
	if err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if err := svc.AliasIdentity(ctx, "app1", "anon-1", "user-42"); err != nil {
		t.Fatalf("AliasIdentity: %v", err)
	}

	res, err := svc.IngestBatch(ctx, "app1", []domain.Event{
		{
			EventID:     "e1",
			Name:        "order.paid",
			AnonymousID: "anon-1",
			Properties:  map[string]any{"plan": "pro", "secret": "raw-token"},
			OccurredAt:  now.Add(-48 * time.Hour),
		},
		{
			EventID:   "e2",
			Name:      "order.paid",
			SubjectID: "user-42",
			// Missing required "plan" -> rejected into ingest_errors.
			Properties: map[string]any{"extra": "bad"},
		},
	}, time.Time{})
	if err != nil {
		t.Fatalf("IngestBatch: %v", err)
	}
	if res.Accepted != 1 || res.Rejected != 1 {
		t.Fatalf("unexpected ingest result: %+v", res)
	}

	// Deduplicate replay of e1.
	resDup, err := svc.IngestBatch(ctx, "app1", []domain.Event{
		{EventID: "e1", Name: "order.paid", SubjectID: "user-42", Properties: map[string]any{"plan": "pro"}},
	}, time.Time{})
	if err != nil || resDup.Deduplicated != 1 || resDup.Accepted != 0 {
		t.Fatalf("expected deduplication: %+v, err=%v", resDup, err)
	}

	recent, _, _ := svc.ListRecentEvents(ctx, "app1", "", "", "", "", 10)
	if len(recent) != 1 || recent[0].SubjectID != "user-42" || recent[0].Properties["secret"] != domain.RedactedValue {
		t.Fatalf("alias resolution or redaction failed: %+v", recent)
	}
	errs, _, _ := svc.ListIngestErrors(ctx, "app1", "", 10)
	if len(errs) != 1 || errs[0].EventID != "e2" {
		t.Fatalf("expected 1 ingest error, got %+v", errs)
	}

	n, err := svc.ArchiveBefore(ctx, now, 100)
	if err != nil || n != 1 || len(arch.objects) != 1 {
		t.Fatalf("ArchiveBefore = (%d, %v), objects=%d", n, err, len(arch.objects))
	}
}

func TestIngestReturnsIDGenerationErrorForRejectedEvent(t *testing.T) {
	store := memory.NewEvents()
	svc := appevents.New(store, nil, nil, nil, brokenID{}, nil)
	bad := math.NaN()

	res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{{
		EventID:   "event-1",
		Name:      "signup",
		SubjectID: "user-1",
		Value:     &bad,
	}}, time.Time{})
	if err == nil || !strings.Contains(err.Error(), "create ingest error ID: no lease") {
		t.Fatalf("IngestBatch = %+v, %v, want ID generation error", res, err)
	}
	if errs, _, listErr := svc.ListIngestErrors(t.Context(), "app", "", 10); listErr != nil || len(errs) != 0 {
		t.Fatalf("ingest errors = %v, %v, want none", errs, listErr)
	}
}

type published struct{ ids, users []string }

func (p *published) PublishEventsIngested(_ context.Context, batch []event.EventIngestedData) error {
	for _, d := range batch {
		p.ids, p.users = append(p.ids, d.EventID), append(p.users, d.UserID)
	}
	return nil
}

// A batch sent again publishes only what it brings that is new, and an event
// the database would refuse does not take the others with it.
func TestIngestPublishesNewEventsAlone(t *testing.T) {
	pub := &published{}
	svc := appevents.New(memory.NewEvents(), nil, nil, pub, memory.IDs("ev"), nil)
	ev := func(id string) domain.Event { return domain.Event{EventID: id, Name: "signup", SubjectID: "u"} }
	nan := math.NaN()
	bad := ev("bad")
	bad.Value = &nan
	for _, step := range []struct {
		batch               []domain.Event
		accepted, dup, fail int
	}{
		{[]domain.Event{ev("1")}, 1, 0, 0},
		{[]domain.Event{ev("1"), ev("2"), ev("2"), bad, ev("nul\x00")}, 1, 2, 2},
	} {
		res, err := svc.IngestBatch(t.Context(), "app", step.batch, time.Time{})
		if err != nil || res.Accepted != step.accepted || res.Deduplicated != step.dup || res.Rejected != step.fail {
			t.Fatalf("IngestBatch = %+v, %v; want %+v", res, err, step)
		}
	}
	if !slices.Equal(pub.ids, []string{"1", "2"}) {
		t.Errorf("published %v, want 1 and 2 once each", pub.ids)
	}
}

// An event that is published says which user it is about, and none for one
// that is nobody's.
func TestIngestedUser(t *testing.T) {
	pub := &published{}
	svc := appevents.New(memory.NewEvents(), nil, nil, pub, memory.IDs("ev"), nil)
	batch := []domain.Event{{EventID: "1", Name: "signup", SubjectID: "ada"}, {EventID: "2", Name: "tick", SubjectID: "system:cron"}, {EventID: "3", Name: "visit", AnonymousID: "a1"}}
	if res, err := svc.IngestBatch(t.Context(), "app", batch, time.Time{}); err != nil || res.Accepted != 3 {
		t.Fatal(res, err)
	}
	if want := []string{"ada", "", ""}; !slices.Equal(pub.users, want) {
		t.Errorf("published the users %q, want %q", pub.users, want)
	}
}

// limited lets nothing more through.
type limited struct{}

func (limited) Allow(context.Context, appevents.Limit, string, int) (bool, error) {
	return false, nil
}

// budget has so many events left by limit and key, and none where it says
// nothing.
type budget map[string]int

func (b budget) Allow(_ context.Context, limit appevents.Limit, key string, n int) (bool, error) {
	name := string(limit) + " " + key
	if b[name] < n {
		return false, nil
	}
	b[name] -= n
	return true, nil
}

// What users and visitors report counts towards a limit of each, and then
// towards that of all users or of all visitors. Visitors who use up theirs
// keep no user out, and neither keeps the backend out.
func TestEverybodyHasTheirOwnLimit(t *testing.T) {
	limits := budget{
		"backend app": 1, "users app": 4, "visitors app": 3,
		"client app:user:ann": 2, "client app:user:bob": 9, "client app:address:192.0.2.1": 1, "client app:address:192.0.2.2": 9,
	}
	svc := appevents.New(memory.NewEvents(), nil, limits, nil, memory.IDs("ev"), nil)
	ann, bob := appevents.Reporter{SubjectID: "ann", Address: "192.0.2.2"}, appevents.Reporter{SubjectID: "bob"}
	here, there := appevents.Reporter{Address: "192.0.2.1"}, appevents.Reporter{Address: "192.0.2.2"}
	for i, step := range []struct {
		by   appevents.Reporter
		n    int
		want bool
	}{
		{here, 1, true}, {here, 1, false}, {there, 2, true}, {there, 1, false}, // no visitor any more
		{ann, 2, true}, {ann, 1, false}, {bob, 2, true}, {bob, 1, false},
	} {
		_, err := svc.IngestFrom(t.Context(), "app", step.by, slices.Repeat([]domain.Event{{Name: "viewed", AnonymousID: "a"}}, step.n), time.Time{})
		if (err == nil) != step.want || err != nil && !strings.Contains(err.Error(), "rate limit") {
			t.Errorf("step %d, %d of %+v = %v, want taken %v", i, step.n, step.by, err, step.want)
		}
	}
	if res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{{Name: "order.paid", SubjectID: "ann"}}, time.Time{}); err != nil || res.Accepted != 1 {
		t.Errorf("the backend's event = %+v, %v, want it taken", res, err)
	}
}

// Neither a user nor a visitor passes their events off as a backend's or the
// platform's, and an ID they take first does not keep a backend's event out.
func TestClientsCannotPoseAsTheBackend(t *testing.T) {
	store, pub := memory.NewEvents(), &published{}
	svc := appevents.New(store, nil, nil, pub, memory.IDs("ev"), nil)
	for name, by := range map[string]appevents.Reporter{"ann": {SubjectID: "ann"}, "nobody": {}} {
		order := domain.Event{EventID: "order-" + name, Name: "order.paid", AnonymousID: "a", Source: "sdk"}
		forged := func(name string) domain.Event { return domain.Event{Name: name, AnonymousID: "a"} }
		res, err := svc.IngestFrom(t.Context(), "app", by, []domain.Event{
			order,
			order,
			forged("till.payment.succeeded"), forged(" Ward.user.registered"), forged("l\u200bark.message.sent"),
			{Name: "viewed", AnonymousID: "a", Source: "platform:till"},
			{EventID: "till:evt_1", Name: "viewed", AnonymousID: "a"},
			forged("tiller.done"),
		}, time.Time{})
		if err != nil || res.Accepted != 2 || res.Deduplicated != 1 || res.Rejected != 5 || !strings.Contains(res.Errors[0], `name must not start with "till."`) {
			t.Fatalf("%s: IngestFrom = %+v, %v", name, res, err)
		}
		order.SubjectID, order.AnonymousID = "bob", ""
		if res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{order}, time.Time{}); err != nil || res.Accepted != 1 {
			t.Errorf("%s: the backend's event = %+v, %v, want it taken", name, res, err)
		}
		// Nor can a backend get in the way of theirs by mistake.
		order.EventID = "client:order-" + name
		if res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{order}, time.Time{}); err != nil || res.Rejected != 1 {
			t.Errorf("%s: a backend's event with a client's ID = %+v, %v, want it refused", name, res, err)
		}
		if len(pub.ids) != 3 || !strings.HasPrefix(pub.ids[0], "client:") || !strings.HasSuffix(pub.ids[0], ":order-"+name) || pub.ids[2] != "order-"+name {
			t.Errorf("%s: published %v, want the client's and the backend's apart", name, pub.ids)
		}
		pub.ids = nil
	}
	list, _, err := svc.ListRecentEvents(t.Context(), "app", "", "", "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		want := "client"
		switch {
		case strings.HasPrefix(e.EventID, "client:") && strings.Contains(e.EventID, ":order-"):
			want = "client:sdk"
		case !strings.HasPrefix(e.EventID, "client:"):
			want = "sdk"
		}
		if e.Source != want {
			t.Errorf("%s is from %q, want %q", e.EventID, e.Source, want)
		}
	}
}

// A backend's exposure of a visitor, for whom it evaluated flags as anon:<ID>,
// is of the same person as what the visitor's own app reports.
func TestBackendNamesAnonymousVisitors(t *testing.T) {
	store := memory.NewEvents()
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	exposed := domain.Event{Name: domain.ExposureEventName, SubjectID: "anon:a-1", Properties: map[string]any{"flag": "pay", "variant": "on"}}
	if res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{exposed}, time.Time{}); err != nil || res.Accepted != 1 {
		t.Fatal(res, err)
	}
	if exposed.SubjectID != "anon:a-1" {
		t.Error("the caller's batch was changed")
	}
	who := func(want string) {
		t.Helper()
		if got, err := store.ListExposures(t.Context(), "app", "prod", "pay", time.Time{}, time.Time{}); err != nil || len(got) != 1 || got[0].SubjectID != want {
			t.Errorf("exposures = %+v, %v, want one of %s", got, err, want)
		}
	}
	who("anon:a-1")
	if err := svc.AliasIdentity(t.Context(), "app", "a-1", "ann"); err != nil {
		t.Fatal(err)
	}
	who("ann")
	if err := svc.AliasIdentity(t.Context(), "app", "a-2", "anon:a-1"); err == nil {
		t.Error("an anonymous ID is linked to another")
	}
}

// An event counts once however often its sender repeats it, and takes the ID
// from nobody else: neither from another user or visitor nor from a backend.
func TestEventIDsAreTheSendersOwn(t *testing.T) {
	store := memory.NewEvents()
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	long := strings.Repeat("a", domain.MaxIdentity-1)
	for _, s := range []struct{ user, anonymous string }{
		{"ann", "a"}, {"bob", "a"}, {"", "a"}, {"", "ann"}, {"", "a:order"}, {"", long + "1"}, {"", long + "2"},
	} {
		for want := range 2 {
			res, err := svc.IngestFrom(t.Context(), "app", appevents.Reporter{SubjectID: s.user}, []domain.Event{{EventID: "order-1", Name: "viewed", AnonymousID: s.anonymous}}, time.Time{})
			if err != nil || res.Deduplicated != want || res.Accepted != 1-want {
				t.Errorf("user %q, visitor %.10q, time %d = %+v, %v", s.user, s.anonymous, want+1, res, err)
			}
		}
	}
	// A user stays who they are whatever anonymous ID they send along.
	if res, err := svc.IngestFrom(t.Context(), "app", appevents.Reporter{SubjectID: "ann"}, []domain.Event{{EventID: "order-1", Name: "viewed"}}, time.Time{}); err != nil || res.Deduplicated != 1 {
		t.Errorf("ann's without the anonymous ID = %+v, %v, want it known", res, err)
	}
	list, _, err := svc.ListRecentEvents(t.Context(), "app", "", "", "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if len(e.EventID) != len("client:")+16+len(":order-1") {
			t.Errorf("stored as %q", e.EventID)
		}
	}
}

// Once a visitor's ID is linked to a user, a backend that says anon:<ID> still
// means the visitor, and one that sends the bare anonymous ID the user.
func TestBackendNamesVisitorsAfterTheLink(t *testing.T) {
	store := memory.NewEvents()
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	if err := svc.AliasIdentity(t.Context(), "app", "a-1", "ann"); err != nil {
		t.Fatal(err)
	}
	if res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{
		{EventID: "visitor", Name: "viewed", SubjectID: "anon:a-1"},
		{EventID: "user", Name: "viewed", AnonymousID: "a-1"},
		{EventID: "both", Name: "viewed", SubjectID: "anon:a-1", AnonymousID: "a-2"},
	}, time.Time{}); err != nil || res.Accepted != 3 {
		t.Fatal(res, err)
	}
	list, _, err := svc.ListRecentEvents(t.Context(), "app", "", "", "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range list {
		got[e.EventID] = e.SubjectID + "/" + e.AnonymousID
	}
	if want := map[string]string{"visitor": "/a-1", "user": "ann/a-1", "both": "/a-1"}; !maps.Equal(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
}

// An app that used up its limit still has its payments counted.
func TestPlatformEventsPassTheAppsLimit(t *testing.T) {
	svc := appevents.New(memory.NewEvents(), nil, limited{}, nil, memory.IDs("ev"), nil)
	batch := []domain.Event{{EventID: "till:1", Name: "till.payment.succeeded", SubjectID: "u"}}
	if res, err := svc.IngestBatch(t.Context(), "app", batch, time.Time{}); !strings.Contains(fmt.Sprint(err), "rate limit") {
		t.Errorf("the app's own event = %+v, %v, want it refused", res, err)
	}
	if res, err := svc.IngestPlatform(t.Context(), "app", batch, time.Time{}); err != nil || res.Accepted != 1 {
		t.Errorf("the platform's event = %+v, %v, want it taken", res, err)
	}
}

// An app cannot pass its events off as the platform's, nor take the ID of a
// payment before till's own event comes, which would then count as sent twice.
func TestAppsCannotForgePlatformEvents(t *testing.T) {
	store := memory.NewEvents()
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	paid := domain.Event{EventID: "till:evt_1", Name: "till.payment.succeeded", SubjectID: "u", Source: "platform:till"}
	event := func(id, source string) domain.Event {
		return domain.Event{EventID: id, Name: "till.payment.succeeded", SubjectID: "u", Source: source}
	}
	res, err := svc.IngestBatch(t.Context(), "app", []domain.Event{
		event("till:evt_1", "sdk"),
		event("ward:evt_1", ""),
		event("lark:evt_1", "edge"),
		event("e1", "platform:till"),
		event("e2", "platform:"),
		event(" Till:evt_1", "sdk"),
		event("\u200bt\u2060ill:evt_1", "sdk"),
		event("WARD:evt_1", "sdk"),
		event("e4", "\t\ufeffPlatform:till"),
		event("e5", "plat\u00adform\ufe0f:till"),
		// Names are free, and so is all that only looks alike.
		event("e3", "till"),
		event("tiller:1", "platform"),
		event("order:till:1", "my-platform:1"),
		event("Till-1", "Platform team"),
		event("until:1", " web "),
		event("家庭👩‍💻:1", "平台"),
	}, time.Time{})
	if err != nil || res.Accepted != 6 || res.Rejected != 10 {
		t.Fatalf("IngestBatch = %+v, %v, want 6 taken and 10 refused", res, err)
	}
	for i, want := range []string{`event_id must not start with "till:"`, `"ward:"`, `"lark:"`, `source must not start with "platform:"`, `"platform:"`, `"till:"`, `"till:"`, `"ward:"`, `"platform:"`, `"platform:"`} {
		if !strings.Contains(res.Errors[i], want) || !strings.HasPrefix(res.Errors[i], fmt.Sprintf("events[%d]: ", i)) {
			t.Errorf("error %d = %q, want it to say %s", i, res.Errors[i], want)
		}
	}
	if refused, _, err := svc.ListIngestErrors(t.Context(), "app", "", 10); err != nil || len(refused) != 10 {
		t.Errorf("ListIngestErrors = %d, %v, want all 10", len(refused), err)
	}
	if res, err := svc.IngestPlatform(t.Context(), "app", []domain.Event{paid}, time.Time{}); err != nil || res.Accepted != 1 {
		t.Errorf("till's own event = %+v, %v, want it taken", res, err)
	}
}

// Events that were written to the archive but not deleted go to the same
// object the next time.
func TestArchiveAgainAfterFailure(t *testing.T) {
	old := time.Now().Add(-72 * time.Hour).UTC().Truncate(24 * time.Hour)
	store := &forgetful{Events: memory.NewEvents()}
	arch := &memArchive{}
	svc := appevents.New(store, arch, nil, nil, memory.IDs("ev"), nil)
	var batch []domain.Event
	for i := range 5 {
		batch = append(batch, domain.Event{EventID: fmt.Sprint(i), AppID: "shop", Name: "viewed", OccurredAt: old})
	}
	if _, err := store.InsertEvents(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.ArchiveBefore(t.Context(), time.Now(), 3); err == nil || n != 0 {
		t.Fatalf("ArchiveBefore = %d, %v, want the failure", n, err)
	}
	if n, err := svc.ArchiveBefore(t.Context(), time.Now(), 3); err != nil || n != 5 {
		t.Fatalf("ArchiveBefore = %d, %v, want all 5", n, err)
	}
	if len(arch.objects) != 2 {
		t.Errorf("%d objects, want one for each batch", len(arch.objects))
	}
}

// The archive of the apps that are named goes, and nothing beside it.
func TestEmptyArchive(t *testing.T) {
	arch := &memArchive{objects: map[string][]byte{}}
	svc := appevents.New(memory.NewEvents(), arch, nil, nil, memory.IDs("ev"), nil)
	kept := []string{"events/shop/notes.txt", "events/shop2/dt=2026-12-01/a.jsonl.gz", "events/sho/dt=2026-12-01/a.jsonl.gz"}
	for _, key := range append([]string{"events/shop/dt=2026-12-01/a.jsonl.gz", "events/shop/dt=2026-12-02/b.jsonl.gz"}, kept...) {
		arch.objects[key] = nil
	}
	if n, err := svc.EmptyArchive(t.Context(), []string{"", "a/b", "shop", "never"}); err != nil || n != 2 {
		t.Errorf("deleted %d, %v; want 2", n, err)
	}
	if got := slices.Sorted(maps.Keys(arch.objects)); !slices.Equal(got, slices.Sorted(slices.Values(kept))) {
		t.Errorf("left %q", got)
	}
	if n, err := appevents.New(memory.NewEvents(), nil, nil, nil, memory.IDs("ev"), nil).EmptyArchive(t.Context(), []string{"shop"}); err != nil || n != 0 {
		t.Errorf("without an archive: %d, %v", n, err)
	}
}
