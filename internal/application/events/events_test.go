package events

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/mast/api/event"
	domain "github.com/luminyra/mast/internal/domain/events"
)

type memEventStore struct {
	mu      sync.Mutex
	schemas map[string]domain.Schema
	events  []domain.Event
	seen    map[string]struct{}
	errors  []domain.IngestError
	aliases map[string]string
	// deleteErr fails the next deletion.
	deleteErr error
}

func newMemEventStore() *memEventStore {
	return &memEventStore{
		schemas: map[string]domain.Schema{},
		seen:    map[string]struct{}{},
		aliases: map[string]string{},
	}
}

func (m *memEventStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *memEventStore) UpsertSchema(_ context.Context, s domain.Schema) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.schemas[s.AppID+":"+s.Name] = s
	return nil
}

func (m *memEventStore) GetSchema(_ context.Context, appID, name string) (domain.Schema, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.schemas[appID+":"+name]
	return s, ok, nil
}

func (m *memEventStore) ListSchemas(_ context.Context, appID string) ([]domain.Schema, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Schema
	for _, s := range m.schemas {
		if s.AppID == appID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memEventStore) DeleteSchema(_ context.Context, appID, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := appID + ":" + name
	_, ok := m.schemas[k]
	delete(m.schemas, k)
	return ok, nil
}

func (m *memEventStore) InsertEvents(_ context.Context, batch []domain.Event) ([]domain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var inserted []domain.Event
	for _, ev := range batch {
		k := ev.AppID + ":" + ev.EventID
		if _, exists := m.seen[k]; exists {
			continue
		}
		m.seen[k] = struct{}{}
		m.events = append(m.events, ev)
		inserted = append(inserted, ev)
	}
	return inserted, nil
}

func (m *memEventStore) RecordIngestErrors(_ context.Context, errs []domain.IngestError) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errors = append(m.errors, errs...)
	return nil
}

func (m *memEventStore) UpsertAlias(_ context.Context, a domain.Alias) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.aliases[a.AppID+":"+a.AnonymousID] = a.SubjectID
	return nil
}

func (m *memEventStore) ResolveAliases(_ context.Context, appID string, anonymousIDs []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for _, id := range anonymousIDs {
		if s, ok := m.aliases[appID+":"+id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (m *memEventStore) ListRecentEvents(_ context.Context, appID, _, _, _ string, _ Position, limit int) ([]domain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Event
	for _, e := range m.events {
		if e.AppID == appID {
			out = append(out, e)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memEventStore) DeleteIngestErrors(context.Context, time.Time) error { return nil }

func (m *memEventStore) ListIngestErrors(_ context.Context, appID string, _ Position, _ int) ([]domain.IngestError, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.IngestError
	for _, e := range m.errors {
		if e.AppID == appID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *memEventStore) RollUp(context.Context, domain.Granularity, time.Time) (int, error) {
	return 0, nil
}

func (m *memEventStore) QueryMetricSeries(_ context.Context, _, _, _ string, _ domain.Granularity, _, _ time.Time) ([]domain.MetricPoint, error) {
	return nil, nil
}

func (m *memEventStore) StartArchive(context.Context, time.Time) error { return nil }

func (m *memEventStore) ListArchiveBatch(_ context.Context, before time.Time, _ domain.Event, limit int) ([]domain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Event
	for _, e := range m.events {
		if e.OccurredAt.Before(before) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *memEventStore) DeleteArchivedEvents(_ context.Context, appID string, eventIDs []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.deleteErr; err != nil {
		m.deleteErr = nil
		return err
	}
	del := map[string]struct{}{}
	for _, id := range eventIDs {
		del[id] = struct{}{}
	}
	var kept []domain.Event
	for _, e := range m.events {
		if e.AppID == appID {
			if _, ok := del[e.EventID]; ok {
				continue
			}
		}
		kept = append(kept, e)
	}
	m.events = kept
	return nil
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
	store := newMemEventStore()
	arch := &memArchive{}
	svc := New(store, arch, nil, nil, nil, nil)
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
	}, Actor{})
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
	svc := New(newMemEventStore(), nil, nil, pub, nil, nil)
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

// Events that were written to the archive but not deleted go to the same
// object the next time.
func TestArchiveAgainAfterFailure(t *testing.T) {
	old := time.Now().Add(-72 * time.Hour).UTC().Truncate(24 * time.Hour)
	store := newMemEventStore()
	arch := &memArchive{}
	svc := New(store, arch, nil, nil, nil, nil)
	for i := range 5 {
		store.events = append(store.events, domain.Event{EventID: fmt.Sprint(i), AppID: "shop", Name: "viewed", OccurredAt: old})
	}
	store.deleteErr = errors.New("connection lost")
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
