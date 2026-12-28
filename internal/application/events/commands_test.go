package events_test

import (
	"context"
	"slices"
	"testing"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/writ"
)

// testEventsStore wraps memory.Events with lightweight stubs for the
// ErasureStore methods that memory.Events leaves unimplemented.
type testEventsStore struct {
	*memory.Events
}

func (testEventsStore) StartErasure(context.Context, domain.Erasure) (bool, error) { return true, nil }
func (testEventsStore) HasEvent(context.Context, string, string) (bool, error)     { return false, nil }
func (testEventsStore) MeasuredComings(context.Context, string) ([]domain.Measured, error) {
	return nil, nil
}
func (testEventsStore) ErasureApps(context.Context, ...string) ([]string, error) { return nil, nil }
func (testEventsStore) ErasureStatus(context.Context, string) ([]appevents.ErasureCount, error) {
	return nil, nil
}
func (testEventsStore) SubjectRecords(context.Context, string, []string) ([]appevents.SubjectRecord, error) {
	return nil, nil
}
func (testEventsStore) ErasedMixed(context.Context) (time.Time, error) { return time.Time{}, nil }
func (testEventsStore) MixErased(context.Context, time.Time) error     { return nil }
func (testEventsStore) NoteErasedMixed(context.Context, time.Time) error {
	return nil
}

func TestWriteCommandsInvokeLayersAndReadsStayOutsideWrit(t *testing.T) {
	ctx := context.Background()
	var seen []string
	record := writ.Middleware(func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		if call.Kind != writ.CommandKind {
			t.Errorf("unexpected kind %q for %q", call.Kind, call.Operation)
		}
		seen = append(seen, call.Operation)
		return next(ctx)
	})

	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	svc := appevents.New(testEventsStore{memory.NewEvents()}, nil, nil, nil, memory.IDs("ev"), nil)
	svc.SetClock(func() time.Time { return now })
	svc.Layers = []writ.Layer{record}
	actor := appevents.Actor{Kind: "user", ID: "ada"}

	if _, err := svc.RegisterSchema(ctx, domain.Schema{
		AppID: "shop",
		Name:  "checkout.started",
		Fields: []domain.Field{
			{Name: "plan", Type: domain.FieldString},
		},
	}, actor); err != nil {
		t.Fatalf("RegisterSchema: %v", err)
	}
	if _, err := svc.IngestBatch(ctx, "shop", []domain.Event{
		{Name: "checkout.started", SubjectID: "u1", Env: "prod", Source: "backend", OccurredAt: now},
	}, now); err != nil {
		t.Fatalf("IngestBatch: %v", err)
	}
	if _, err := svc.IngestFrom(ctx, "shop", appevents.Reporter{SubjectID: "u1"}, []domain.Event{
		{Name: "checkout.started", Env: "prod", Source: "web", OccurredAt: now},
	}, now); err != nil {
		t.Fatalf("IngestFrom: %v", err)
	}
	if _, err := svc.IngestPlatform(ctx, "shop", []domain.Event{
		{Name: "ward.user.created", SubjectID: "u1", Env: "prod", Source: "platform:ward", OccurredAt: now},
	}, now); err != nil {
		t.Fatalf("IngestPlatform: %v", err)
	}
	if err := svc.AliasIdentity(ctx, "shop", "anon-1", "u1"); err != nil {
		t.Fatalf("AliasIdentity: %v", err)
	}
	if err := svc.ClaimIdentity(ctx, "shop", "anon-2", "u1"); err != nil {
		t.Fatalf("ClaimIdentity: %v", err)
	}
	if err := svc.RollUp(ctx, domain.GranularityHour); err != nil {
		t.Fatalf("RollUp: %v", err)
	}
	if err := svc.ForgetIngestErrors(ctx, time.Hour); err != nil {
		t.Fatalf("ForgetIngestErrors: %v", err)
	}
	if _, err := svc.DeleteUser(ctx, "shop", "u2", domain.Event{
		EventID: "ev-del-u2", Name: "ward.user.deleted", SubjectID: "u2", Env: "prod", Source: "platform:ward", OccurredAt: now,
	}); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := svc.EraseUser(ctx, "shop", "u1"); err != nil {
		t.Fatalf("EraseUser: %v", err)
	}
	if _, err := svc.EraseStored(ctx, time.Second); err != nil {
		t.Fatalf("EraseStored: %v", err)
	}
	if _, err := svc.EraseArchived(ctx, time.Hour, time.Second); err != nil {
		t.Fatalf("EraseArchived: %v", err)
	}
	if err := svc.ForgetErased(ctx); err != nil {
		t.Fatalf("ForgetErased: %v", err)
	}
	if _, err := svc.ArchiveBefore(ctx, now, 100); err != nil {
		t.Fatalf("ArchiveBefore: %v", err)
	}
	if _, err := svc.EmptyArchive(ctx, []string{"shop"}); err != nil {
		t.Fatalf("EmptyArchive: %v", err)
	}
	if err := svc.EmptyApp(ctx, "shop"); err != nil {
		t.Fatalf("EmptyApp: %v", err)
	}
	if _, err := svc.DeleteSchema(ctx, "shop", "checkout.started", actor); err != nil {
		t.Fatalf("DeleteSchema: %v", err)
	}

	want := []string{
		"events.RegisterSchema",
		"events.IngestBatch",
		"events.IngestFrom",
		"events.IngestPlatform",
		"events.AliasIdentity",
		"events.ClaimIdentity",
		"events.RollUp",
		"events.ForgetIngestErrors",
		"events.DeleteUser",
		"events.EraseUser",
		"events.EraseStored",
		"events.EraseArchived",
		"events.ForgetErased",
		"events.ArchiveBefore",
		"events.EmptyArchive",
		"events.EmptyApp",
		"events.DeleteSchema",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("commands = %v, want %v", seen, want)
	}

	// Pure read queries must NOT pass through writ command layers.
	seen = nil
	if _, err := svc.ListSchemas(ctx, "shop"); err != nil {
		t.Fatalf("ListSchemas: %v", err)
	}
	if _, _, err := svc.ListRecentEvents(ctx, "shop", "prod", "", "", "", 10); err != nil {
		t.Fatalf("ListRecentEvents: %v", err)
	}
	if _, _, err := svc.ListIngestErrors(ctx, "shop", "", 10); err != nil {
		t.Fatalf("ListIngestErrors: %v", err)
	}
	if _, err := svc.QueryMetricSeries(ctx, "shop", "prod", "checkout.started", "hour", now.Add(-time.Hour), now); err != nil {
		t.Fatalf("QueryMetricSeries: %v", err)
	}
	if _, err := svc.UserRecords(ctx, "shop", nil); err != nil {
		t.Fatalf("UserRecords: %v", err)
	}
	if _, err := svc.ErasureStatus(ctx, "shop"); err != nil {
		t.Fatalf("ErasureStatus: %v", err)
	}
	if _, err := svc.Erased(ctx, "shop", []string{"u1"}); err != nil {
		t.Fatalf("Erased: %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("read queries invoked command layers: %v", seen)
	}
}
