package events

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSchemaValidation(t *testing.T) {
	s := Schema{
		AppID:  "app1",
		Name:   "checkout.completed",
		Strict: true,
		Fields: []Field{
			{Name: "plan", Type: FieldString, Required: true, EnumValues: []string{"free", "pro"}},
			{Name: "amount", Type: FieldNumber, Required: true},
			{Name: "trial", Type: FieldBool},
		},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("schema.Validate: %v", err)
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro", "amount": 19.99, "trial": false}); err != nil {
		t.Fatalf("valid props rejected: %v", err)
	}
	if err := s.ValidateProperties(map[string]any{"plan": "enterprise", "amount": 10.0}); err == nil {
		t.Fatalf("expected enum error")
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro", "amount": 10.0, "extra": "nope"}); err == nil {
		t.Fatalf("expected strict extra field error")
	}
	if err := s.ValidateProperties(map[string]any{"plan": "pro"}); err == nil {
		t.Fatalf("expected missing required field error")
	}
}

func TestNormalizeTimestamp(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	// Client clock is 10 minutes fast: sentAt = now + 10m, occurredAt = now + 9m -> adjusted to now - 1m.
	got := NormalizeTimestamp(now.Add(9*time.Minute), now.Add(10*time.Minute), now)
	want := now.Add(-1 * time.Minute)
	if !got.Equal(want) {
		t.Fatalf("NormalizeTimestamp = %v, want %v", got, want)
	}
	// Far future without sentAt gets clamped to receivedAt.
	gotFuture := NormalizeTimestamp(now.Add(2*time.Hour), time.Time{}, now)
	if !gotFuture.Equal(now) {
		t.Fatalf("future timestamp not clamped: %v", gotFuture)
	}
}

// What an event may be is limited, whoever sends it: it is summed up with
// others, and the IDs in it are in indexes.
func TestEventLimits(t *testing.T) {
	with := func(change func(*Event)) Event {
		e := Event{EventID: "1", AppID: "shop", Env: "prod", Name: "paid", SubjectID: "u-1", AnonymousID: "a-1"}
		change(&e)
		return e
	}
	value := func(v float64) Event { return with(func(e *Event) { e.Value = &v }) }
	longest := strings.Repeat("é", MaxIdentity)
	for name, tt := range map[string]struct {
		event Event
		ok    bool
	}{
		"plain":                 {with(func(*Event) {}), true},
		"no value":              {value(0), true},
		"the largest value":     {value(MaxValue), true},
		"the smallest value":    {value(-MaxValue), true},
		"a larger value":        {value(math.Nextafter(MaxValue, math.Inf(1))), false},
		"a smaller value":       {value(-1.7e308), false},
		"infinity":              {value(math.Inf(1)), false},
		"no number":             {value(math.NaN()), false},
		"the longest IDs":       {with(func(e *Event) { e.SubjectID, e.AnonymousID, e.OrgID, e.Source = longest, longest, longest, longest }), true},
		"a longer subject":      {with(func(e *Event) { e.SubjectID = longest + "x" }), false},
		"a longer anonymous ID": {with(func(e *Event) { e.AnonymousID = longest + "x" }), false},
		"a longer organization": {with(func(e *Event) { e.OrgID = longest + "x" }), false},
		"a longer source":       {with(func(e *Event) { e.Source = longest + "x" }), false},
	} {
		for kind, validate := range map[string]func(Event) error{"platform": Event.Validate, "backend": Event.ValidateReported, "client": Event.ValidateClient} {
			if err := validate(tt.event); (err == nil) != tt.ok {
				t.Errorf("%s of a %s: %v, want it taken: %v", name, kind, err, tt.ok)
			}
		}
	}
}
