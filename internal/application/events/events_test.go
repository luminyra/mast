package events_test

import (
	"context"
	"errors"
	"fmt"
	"io"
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

type published struct{ ids []string }

func (p *published) PublishEventsIngested(_ context.Context, batch []event.EventIngestedData) error {
	for _, d := range batch {
		p.ids = append(p.ids, d.EventID)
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

// limited lets nothing more through.
type limited struct{}

func (limited) Allow(context.Context, string, int) (bool, error) { return false, nil }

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
