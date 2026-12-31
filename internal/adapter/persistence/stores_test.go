//go:build integration

package persistence_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/adapter/persistence"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// A draft is published and rolled back to, and the releases read as they
// were written.
func TestReleasesOnPostgres(t *testing.T) {
	svc, ctx := appflags.New(persistence.NewFlagStore(open(t)), nil, nil, nil), t.Context()
	who := appflags.Actor{Kind: "user", ID: "ada"}
	draft, err := svc.PutDraft(ctx, app, "prod", `{"flags":{"pay":{"default":"on"}}}`, 0, 0, who)
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.PublishRelease(ctx, app, "prod", appflags.Publication{Comment: "first", DraftRevision: draft.Revision}, who)
	if err != nil {
		t.Fatal(err)
	}
	if d, err := svc.GetDraft(ctx, app, "prod"); err != nil || d.Revision != 0 {
		t.Errorf("draft after its release = %+v, %v, want none", d, err)
	}
	if _, err := svc.PublishRelease(ctx, app, "prod", appflags.Publication{DocumentJSON: `{"flags":{}}`, BaseVersion: 1}, who); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RollbackRelease(ctx, app, "prod", 1, 0, 0, "", who); err != nil {
		t.Fatal(err)
	}
	if snap, err := svc.GetRelease(ctx, app, "prod", 0); err != nil || snap.Version != 3 || snap.SHA256 != first.SHA256 || len(snap.Document.Flags) != 1 {
		t.Errorf("latest = %+v, %v, want the first again", snap, err)
	}
	got, err := svc.GetRelease(ctx, app, "prod", 1)
	if err != nil || got.Comment != "first" || got.PublishedBy != "ada" || got.PublishedAt.Sub(first.PublishedAt).Abs() > time.Microsecond {
		t.Errorf("v1 = %+v, %v, want %+v", got, err, first)
	}
	page, next, err := svc.ListReleases(ctx, app, "prod", "", 2)
	if err != nil || len(page) != 2 || page[0].Version != 3 || next != "2" {
		t.Errorf("ListReleases = %+v, %q, %v", page, next, err)
	}
	if page, next, err = svc.ListReleases(ctx, app, "prod", next, 2); err != nil || len(page) != 1 || page[0].Version != 1 || next != "" {
		t.Errorf("last page = %+v, %q, %v", page, next, err)
	}
}

func TestSchemasOnPostgres(t *testing.T) {
	store, ctx := persistence.NewEventStore(open(t)), t.Context()
	want := events.Schema{
		AppID: app, Name: "order.paid", Description: "An order was paid.", Strict: true, UpdatedAt: time.Now().UTC().Truncate(time.Microsecond),
		Fields: []events.Field{{Name: "plan", Type: events.FieldString, Required: true}},
	}
	if err := store.UpsertSchema(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := store.GetSchema(ctx, app, want.Name); err != nil || !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("GetSchema = %+v, %v, %v, want %+v", got, ok, err, want)
	}
	if list, err := store.ListSchemas(ctx, app); err != nil || !reflect.DeepEqual(list, []events.Schema{want}) {
		t.Errorf("ListSchemas = %+v, %v", list, err)
	}
	if ok, err := store.DeleteSchema(ctx, app, want.Name); err != nil || !ok {
		t.Errorf("DeleteSchema = %v, %v", ok, err)
	}
	if list, err := store.ListSchemas(ctx, app); err != nil || len(list) != 0 {
		t.Errorf("ListSchemas = %+v, %v, want none", list, err)
	}
}

// An experiment reads as it was written in each state, without a start or an
// end that it does not have yet.
func TestExperimentsOnPostgres(t *testing.T) {
	db, ctx := open(t), t.Context()
	svc := appexp.New(persistence.NewExperimentStore(db), persistence.NewEventStore(db), nil, nil, memory.IDs("exp"))
	now := time.Now().UTC().Truncate(time.Microsecond)
	svc.SetClock(func() time.Time { return now })
	exp, err := svc.Create(ctx, experiments.Experiment{
		AppID: app, Env: "prod", Name: "checkout", Hypothesis: "one page sells more", FlagKey: "checkout", ControlVariant: "a",
		ExpectedWeights:  []experiments.VariantWeight{{Variant: "a", Weight: 50}, {Variant: "b", Weight: 50}},
		PrimaryMetric:    experiments.MetricDefinition{Name: "paid", EventName: "order.paid", Kind: experiments.MetricConversion},
		GuardrailMetrics: []experiments.MetricDefinition{{Name: "refunds", EventName: "order.refunded", Kind: experiments.MetricConversion}},
	}, appexp.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	stored := func(want experiments.Experiment) {
		t.Helper()
		if got, err := svc.Get(ctx, app, "prod", exp.ID); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Get = %+v, %v\nwant %+v", got, err, want)
		}
		if list, err := svc.List(ctx, app, "prod"); err != nil || !reflect.DeepEqual(list, []experiments.Experiment{want}) {
			t.Errorf("List = %+v, %v\nwant %+v alone", list, err, want)
		}
	}
	stored(exp)
	if !exp.StartedAt.IsZero() || !exp.EndedAt.IsZero() {
		t.Errorf("a draft has times: %+v", exp)
	}
	if exp, err = svc.Start(ctx, app, "prod", exp.ID, appexp.Actor{}); err != nil || !exp.StartedAt.Equal(now) {
		t.Fatalf("Start = %+v, %v", exp, err)
	}
	stored(exp)
	if exp, err = svc.Pause(ctx, app, "prod", exp.ID, appexp.Actor{}); err != nil {
		t.Fatal(err)
	}
	stored(exp)
	now = now.Add(time.Hour)
	if exp, err = svc.Conclude(ctx, app, "prod", exp.ID, "b", "shipped", appexp.Actor{}); err != nil || !exp.EndedAt.Equal(now) {
		t.Fatalf("Conclude = %+v, %v", exp, err)
	}
	stored(exp)
}
