//go:build integration

package persistence_test

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/errs"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/testkit/memory"
)

// An event that PostgreSQL has no room for, in an index or in text, is
// rejected without the others of its batch, and so is one of somebody with an ID
// that mast could not note when they are deleted. Properties have no such limit.
func TestBadEventIsRejectedAlone(t *testing.T) {
	db := open(t)
	svc := appevents.New(persistence.NewEventStore(db), nil, nil, nil, memory.IDs("ev"), nil)
	// Random, as an index compresses what repeats.
	var b strings.Builder
	for b.Len() < 20_000 {
		b.WriteString(rand.Text())
	}
	long, wide := b.String(), strings.Repeat("😀", 128)
	exposure := func(flag any) events.Event {
		return events.Event{Name: events.ExposureEventName, SubjectID: "u", Properties: map[string]any{"flag": flag, "variant": "a"}}
	}
	for name, c := range map[string]struct {
		event    events.Event
		rejected int
	}{
		"flag of a long array":   {exposure([]any{long}), 1},
		"flag of a long object":  {exposure(map[string]any{"key": long}), 1},
		"flag of a number":       {exposure(1.0), 1},
		"flag of null":           {exposure(nil), 1},
		"long flag":              {exposure(long), 1},
		"NUL in anonymous ID":    {events.Event{Name: "viewed", AnonymousID: "x\x00"}, 1},
		"long event ID":          {events.Event{EventID: long, Name: "viewed", SubjectID: "u"}, 1},
		"long name":              {events.Event{Name: long, SubjectID: "u"}, 1},
		"long env":               {events.Event{Env: long, Name: "viewed", SubjectID: "u"}, 1},
		"flag":                   {exposure("checkout"), 0},
		"exposure without flag":  {events.Event{Name: events.ExposureEventName, SubjectID: "u"}, 0},
		"flag of another event":  {events.Event{Name: "viewed", SubjectID: "u", Properties: map[string]any{"flag": []any{long}}}, 0},
		"long variant":           {events.Event{Name: events.ExposureEventName, SubjectID: "u", Properties: map[string]any{"flag": "f", "variant": long}}, 0},
		"longest indexed fields": {events.Event{EventID: wide + wide, Name: wide, Env: wide[:4*64], SubjectID: "u"}, 0},
		"longest IDs":            {events.Event{Name: "viewed", SubjectID: wide, AnonymousID: wide, OrgID: wide, Source: wide}, 0},
		"long subject":           {events.Event{Name: "viewed", SubjectID: long}, 1},
		"long organization":      {events.Event{Name: "viewed", SubjectID: "u", OrgID: long}, 1},
		"long source":            {events.Event{Name: "viewed", SubjectID: "u", Source: long}, 1},
		"long anonymous ID":      {events.Event{Name: "viewed", AnonymousID: long}, 1},
	} {
		res, err := svc.IngestBatch(t.Context(), app, []events.Event{c.event, {Name: "viewed", SubjectID: "u"}}, time.Time{})
		if err != nil || res.Rejected != c.rejected || res.Accepted != 2-c.rejected {
			t.Errorf("%s: %d accepted, %d rejected, %.150v; want %d rejected", name, res.Accepted, res.Rejected, err, c.rejected)
		}
	}

	invalid := func(what string, err error) {
		t.Helper()
		if code, _ := errs.Code.From(err); code != fault.CodeInvalidArgument {
			t.Errorf("%s = %.150v, want it refused as invalid", what, err)
		}
	}
	instances := appflags.New(persistence.NewFlagStore(db), nil, nil, nil)
	_, err := instances.ReportInstance(t.Context(), flags.InstanceStatus{AppID: app, Env: "prod", InstanceID: long})
	invalid("a long instance ID", err)
	invalid("NUL in an alias", svc.AliasIdentity(t.Context(), app, "x\x00", "u"))
}
