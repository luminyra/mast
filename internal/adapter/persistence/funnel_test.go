//go:build integration

package persistence_test

import (
	"slices"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/memory"
)

func TestFunnel(t *testing.T) {
	ctx := t.Context()
	store := persistence.NewEventStore(open(t))
	svc := appevents.New(store, nil, nil, nil, memory.IDs("ev"), nil)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	in := func(id, name, visitor, link string, minutes int) events.Event {
		return events.Event{
			EventID: "beacon:" + id, Source: "beacon", Name: name, Env: "prod", AnonymousID: "beacon_" + visitor,
			Properties: map[string]any{"campaign": "summer", "channel": "social", "placement": "site", "link": link},
			OccurredAt: start.Add(time.Duration(minutes) * time.Minute),
		}
	}
	other := in("staging", "landing", "alice", "two", 3)
	other.Env = "staging"
	batch := []events.Event{
		in("a1", "redirect", "alice", "one", -1),
		in("a2", "redirect", "alice", "two", 0),
		in("a3", "landing", "alice", "two", 1),
		in("a4", "landing", "alice", "two", 2),
		in("a4", "landing", "alice", "two", 2),
		in("a5", "redirect", "alice", "three", 8),
		in("a6", "ward.user.created", "alice", "two", 3),
		in("b1", "landing", "bob", "two", 1),
		in("b2", "redirect", "bob", "two", 2),
		in("b3", "landing", "bob", "two", 10),
		in("c1", "landing", "carol", "other", 2),
		other,
	}
	batch[0].Properties["referral"] = "true"
	batch[1].Properties["referral"] = "false"
	for _, tenant := range []string{app, "another"} {
		if got, err := svc.IngestBatch(ctx, tenant, batch, time.Time{}); err != nil || got.Accepted != len(batch)-1 || got.Deduplicated != 1 {
			t.Fatalf("ingest = %+v, %v", got, err)
		}
	}
	// Ward may arrive before the anonymous visitor is linked. A user who
	// already existed when they visited is not a new registration.
	var ward []events.Event
	for _, id := range []string{"alice", "bob", "carol"} {
		at := start.Add(5 * time.Minute)
		if id == "bob" {
			at = start
		}
		ward = append(ward, events.Event{EventID: "ward:" + id, SubjectID: id, Source: "platform:ward", Name: events.UserCreated, OccurredAt: at})
	}
	if got, err := svc.IngestPlatform(ctx, app, ward, time.Time{}); err != nil || got.Accepted != 3 {
		t.Fatalf("ward = %+v, %v", got, err)
	}
	q := appevents.Funnel{
		Env: "prod", Source: "beacon", Campaign: "summer", Channel: "social", Placement: "site", Link: "two",
		StartTime: start, EndTime: start.Add(10 * time.Minute), Steps: []string{"redirect", "landing", "landing", "ward.user.created"},
	}
	check := func(want ...appevents.FunnelStep) {
		t.Helper()
		got, err := store.QueryFunnel(ctx, app, q)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%+v: got %+v, %v, want %+v", q, got, err, want)
		}
	}
	expect := []appevents.FunnelStep{
		{Name: "redirect", Count: 2, Unique: 2, Reached: 2},
		{Name: "landing", Count: 3, Unique: 2, Reached: 1},
		{Name: "landing", Count: 3, Unique: 2, Reached: 1},
		{Name: events.UserCreated},
	}
	check(expect...)
	for _, user := range []string{"alice", "bob", "carol"} {
		if err := svc.ClaimIdentity(ctx, app, "beacon_"+user, user); err != nil {
			t.Fatal(err)
		}
	}
	expect[3] = appevents.FunnelStep{Name: events.UserCreated, Count: 1, Unique: 1, Reached: 1}
	check(expect...)
	q.Referral = "false"
	check(expect...)
	q.Referral = "true"
	check(appevents.FunnelStep{Name: "redirect"}, appevents.FunnelStep{Name: "landing"}, appevents.FunnelStep{Name: "landing"}, appevents.FunnelStep{Name: events.UserCreated})
	q.Referral = ""
	q.Attribution = "first"
	expect[3] = appevents.FunnelStep{Name: events.UserCreated}
	check(expect...)
	q.Link, q.Steps = "one", []string{events.UserCreated}
	check(appevents.FunnelStep{Name: events.UserCreated, Count: 1, Unique: 1, Reached: 1})
	q.Referral = "false"
	check(appevents.FunnelStep{Name: events.UserCreated})
	q.Referral = "true"
	check(appevents.FunnelStep{Name: events.UserCreated, Count: 1, Unique: 1, Reached: 1})
	q.Channel = "missing"
	check(appevents.FunnelStep{Name: events.UserCreated})
	if err := store.StartArchive(ctx, start.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueryFunnel(ctx, app, q); err == nil {
		t.Fatal("incomplete attribution history was reported as complete")
	}
}
