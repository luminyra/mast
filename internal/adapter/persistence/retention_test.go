//go:build integration

package persistence_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/errs"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/wake"
)

// A backend that is gone is no longer listed, and nothing keeps its row.
func TestInstancesExpire(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	svc := appflags.New(persistence.NewFlagStore(db), nil, nil, nil)
	report := func(id string) {
		t.Helper()
		if _, err := svc.ReportInstance(ctx, domain.InstanceStatus{AppID: app, Env: "prod", InstanceID: id, AppliedVersion: 1}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	svc.SetClock(func() time.Time { return now.Add(-3 * time.Minute) })
	report("gone")
	svc.SetClock(func() time.Time { return now.Add(-time.Minute) })
	report("here")
	svc.SetClock(func() time.Time { return now })

	list, err := svc.ListInstances(ctx, app, "prod")
	if err != nil || len(list) != 1 || list[0].InstanceID != "here" {
		t.Errorf("ListInstances = %+v, %v; want only the one that still reports", list, err)
	}
	if err := svc.ExpireInstances(ctx); err != nil {
		t.Fatal(err)
	}
	left, err := db.Get[int64](ctx, `SELECT count(*) FROM flag_instances WHERE app_id = @app`, cask.Args{"app": app})
	if err != nil || left != 1 {
		t.Errorf("%d rows left, %v; want 1", left, err)
	}
}

// Pages follow one another without a gap or a repeat, also through rows of
// the same time, and with new ones arriving in between.
func TestPages(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	store := persistence.NewEventStore(db)
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	now := time.Now().UTC().Truncate(time.Microsecond)

	var want []string
	insert := func(id string, at time.Time) {
		t.Helper()
		if _, err := db.Exec(ctx, `
			INSERT INTO ingest_errors (id, app_id, event_id, event_name, reason, payload_json, occurred_at)
			VALUES (@id, @app, @id, 'signup', 'bad', '{}', @at)`, cask.Args{"id": app + id, "app": app, "at": at}); err != nil {
			t.Fatal(err)
		}
		e := arrived(app+id, "ann", at)
		if _, err := store.InsertEvents(ctx, []events.Event{e}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 7 {
		// Three of a time, the last of each first.
		insert(fmt.Sprint(i), now.Add(-time.Duration(i/3)*time.Minute))
	}
	for _, i := range []int{2, 1, 0, 5, 4, 3, 6} {
		want = append(want, app+fmt.Sprint(i))
	}

	read := func(list func(token string) ([]string, string, error)) (got []string) {
		t.Helper()
		token := ""
		for range 10 {
			ids, next, err := list(token)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, ids...)
			if next == "" {
				return got
			}
			token = next
			insert("new"+token, now.Add(time.Hour))
		}
		t.Fatal("the pages do not end")
		return nil
	}
	evs := read(func(token string) (ids []string, _ string, _ error) {
		list, next, err := svc.ListRecentEvents(ctx, app, "prod", "", "", token, 2)
		for _, e := range list {
			ids = append(ids, e.EventID)
		}
		return ids, next, err
	})
	if !slices.Equal(evs, want) {
		t.Errorf("events = %v, want %v", evs, want)
	}
	if _, err := db.Exec(ctx, `DELETE FROM ingest_errors WHERE app_id = @app AND occurred_at > @now`, cask.Args{"app": app, "now": now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM events WHERE app_id = @app AND occurred_at > @now`, cask.Args{"app": app, "now": now}); err != nil {
		t.Fatal(err)
	}
	rejected := read(func(token string) (ids []string, _ string, _ error) {
		list, next, err := svc.ListIngestErrors(ctx, app, token, 2)
		for _, e := range list {
			ids = append(ids, e.ID)
		}
		return ids, next, err
	})
	if !slices.Equal(rejected, want) {
		t.Errorf("rejected = %v, want %v", rejected, want)
	}
	for _, token := range []string{"!", "eA", "MSAA"} {
		_, _, err := svc.ListRecentEvents(ctx, app, "", "", "", token, 2)
		if code, _ := errs.Code.From(err); code != fault.CodeInvalidArgument {
			t.Errorf("token %q: %v, want an invalid argument", token, err)
		}
	}

	flags := appflags.New(persistence.NewFlagStore(db), nil, nil, nil)
	for base := range int64(5) {
		if _, err := flags.PublishRelease(ctx, app, "prod", appflags.Publication{BaseVersion: base, DocumentJSON: `{"flags":{}}`}, appflags.Actor{}); err != nil {
			t.Fatal(err)
		}
	}
	var versions []int64
	for token := ""; ; {
		list, next, err := flags.ListReleases(ctx, app, "prod", token, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range list {
			versions = append(versions, r.Version)
		}
		if token = next; token == "" {
			break
		}
	}
	if !slices.Equal(versions, []int64{5, 4, 3, 2, 1}) {
		t.Errorf("releases = %v", versions)
	}
}

// Records of events that were not taken do not pile up.
func TestForgetIngestErrors(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	svc := appevents.New(persistence.NewEventStore(db), nil, nil, nil, memory.IDs("ev"), nil)
	now := time.Now().UTC()
	for _, age := range []time.Duration{8 * 24 * time.Hour, time.Hour} {
		svc.SetClock(func() time.Time { return now.Add(-age) })
		if _, err := svc.IngestBatch(ctx, app, []events.Event{{EventID: "e", Name: "", SubjectID: "ann"}}, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	svc.SetClock(func() time.Time { return now })
	if list, _, err := svc.ListIngestErrors(ctx, app, "", 0); err != nil || len(list) != 2 {
		t.Fatalf("%d rejected, %v; want 2", len(list), err)
	}
	if err := svc.ForgetIngestErrors(ctx, 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if list, _, err := svc.ListIngestErrors(ctx, app, "", 0); err != nil || len(list) != 1 {
		t.Errorf("%d left, %v; want 1", len(list), err)
	}
}

type auditLog []string

func (l *auditLog) Record(_ context.Context, e appflags.AuditEvent) error {
	attrs, err := json.Marshal(e.Attrs)
	if err != nil {
		return err
	}
	*l = append(*l, fmt.Sprint(e.ActorID, " ", e.Action, " ", e.Resource, " ", e.ResourceID, " ", string(attrs)))
	return nil
}

func (*auditLog) Query(context.Context, string, wake.Query) (wake.Page, error) {
	return wake.Page{}, nil
}

// Who changed what events must look like is on record.
func TestSchemaChangesAreAudited(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	var log auditLog
	svc := appevents.New(persistence.NewEventStore(db), nil, nil, nil, memory.IDs("ev"), &log)
	ann := appflags.Actor{Kind: "user", ID: "ann"}
	if _, err := svc.RegisterSchema(ctx, events.Schema{AppID: app, Name: "signup", Strict: true, Fields: []events.Field{{Name: "plan", Type: events.FieldString}}}, ann); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		// The second finds nothing to delete.
		if _, err := svc.DeleteSchema(ctx, app, "signup", ann); err != nil {
			t.Fatal(err)
		}
	}
	want := auditLog{`ann schema.registered schema signup {"field_count":1,"strict":true}`, `ann schema.deleted schema signup null`}
	if !slices.Equal(log, want) {
		t.Errorf("audit = %q, want %q", log, want)
	}
}
