package memory

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
)

var (
	_ appevents.Store            = (*Events)(nil)
	_ appexp.ExposureEventReader = (*Events)(nil)
)

// Events is an appevents.Store and an appexp.ExposureEventReader in memory. Its Tx does not roll back.
//
// Of what is about deleted users it only refuses those that Delete names.
type Events struct {
	appevents.ErasureStore

	mu      sync.Mutex
	deleted map[string]time.Time
	schemas map[string]evdomain.Schema
	events  []evdomain.Event
	seen    map[string]struct{}
	errors  []evdomain.IngestError
	aliases map[string]evdomain.Alias
}

// NewEvents returns an empty store.
func NewEvents() *Events {
	return &Events{
		schemas: map[string]evdomain.Schema{},
		seen:    map[string]struct{}{},
		aliases: map[string]evdomain.Alias{},
		deleted: map[string]time.Time{},
	}
}

// EmptyApp deletes the events of an app, up to limit, whether or not it is served.
func (m *Events) EmptyApp(_ context.Context, app string, limit int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	m.events = slices.DeleteFunc(m.events, func(ev evdomain.Event) bool {
		gone := ev.AppID == app && n < limit
		if gone {
			n++
		}
		return gone
	})
	return n, nil
}

// Delete marks a user of app, or anon:<ID>, as deleted.
func (m *Events) Delete(app, subject string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleted[app+":"+subject] = at
}

func (m *Events) LockIdentities(context.Context, string, bool) error { return nil }

func (m *Events) ErasedIdentities(_ context.Context, app string, users, anonymousIDs []string) (erasedUsers map[string]bool, erasedVisitors map[string]time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	erasedUsers, erasedVisitors = map[string]bool{}, map[string]time.Time{}
	for _, id := range users {
		if _, ok := m.deleted[app+":"+id]; ok {
			erasedUsers[id] = true
		}
	}
	for _, id := range anonymousIDs {
		if at, ok := m.deleted[app+":"+evdomain.AnonymousPrefix+id]; ok {
			erasedVisitors[id] = at
		}
	}
	return erasedUsers, erasedVisitors, nil
}

func (m *Events) Snapshot(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *Events) LockEvents(_ context.Context, app string, ids []string) (map[string]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]evdomain.Event{}
	for _, e := range m.events {
		if e.AppID == app && slices.Contains(ids, e.EventID) {
			out[e.EventID] = e
		}
	}
	return out, nil
}

func (m *Events) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *Events) UpsertSchema(_ context.Context, s evdomain.Schema) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.schemas[s.AppID+":"+s.Name] = s
	return nil
}

func (m *Events) GetSchema(_ context.Context, app, name string) (evdomain.Schema, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.schemas[app+":"+name]
	return s, ok, nil
}

func (m *Events) ListSchemas(_ context.Context, app string) ([]evdomain.Schema, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.Schema
	for _, s := range m.schemas {
		if s.AppID == app {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *Events) DeleteSchema(_ context.Context, app, name string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.schemas[app+":"+name]
	delete(m.schemas, app+":"+name)
	return ok, nil
}

func (m *Events) InsertEvents(_ context.Context, batch []evdomain.Event) ([]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var inserted []evdomain.Event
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

func (m *Events) RecordIngestErrors(_ context.Context, errs []evdomain.IngestError) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errors = append(m.errors, errs...)
	return nil
}

func (m *Events) UpsertAlias(_ context.Context, a evdomain.Alias) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.link(a)
	return nil
}

// link keeps the time of the first link.
func (m *Events) link(a evdomain.Alias) {
	key := a.AppID + ":" + a.AnonymousID
	if old, ok := m.aliases[key]; ok {
		a.CreatedAt = old.CreatedAt
	}
	m.aliases[key] = a
}

// person is whom e counts for.
func (m *Events) person(e evdomain.Event) string {
	if e.SubjectID != "" {
		return e.SubjectID
	}
	if a, ok := m.aliases[e.AppID+":"+e.AnonymousID]; ok && !e.ReceivedAt.After(a.CreatedAt) {
		return a.SubjectID
	}
	return evdomain.AnonymousSubject(e.AnonymousID)
}

func (m *Events) ClaimAlias(_ context.Context, a evdomain.Alias) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.aliases[a.AppID+":"+a.AnonymousID]; ok && old.SubjectID != a.SubjectID {
		return false, nil
	}
	m.link(a)
	return true, nil
}

func (m *Events) ResolveAliases(_ context.Context, appID string, anonymousIDs []string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for _, id := range anonymousIDs {
		if s, ok := m.aliases[appID+":"+id]; ok {
			out[id] = s.SubjectID
		}
	}
	return out, nil
}

func (m *Events) ListRecentEvents(_ context.Context, app, env, name, subj string, _ appevents.Position, limit int) ([]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.Event
	for i := len(m.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := m.events[i]
		if e.AppID != app {
			continue
		}
		if env != "" && e.Env != env {
			continue
		}
		if name != "" && e.Name != name {
			continue
		}
		if id, ok := strings.CutPrefix(subj, evdomain.AnonymousPrefix); ok && id != "" {
			if e.AnonymousID != id {
				continue
			}
		} else if subj != "" && e.SubjectID != subj {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func (m *Events) ListIngestErrors(_ context.Context, app string, _ appevents.Position, limit int) ([]evdomain.IngestError, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.IngestError
	for i := len(m.errors) - 1; i >= 0 && len(out) < limit; i-- {
		if m.errors[i].AppID == app {
			out = append(out, m.errors[i])
		}
	}
	return out, nil
}

func (m *Events) DeleteIngestErrors(context.Context, time.Time) error { return nil }

func (m *Events) RollUp(context.Context, evdomain.Granularity, time.Time) (int, error) {
	return 0, nil
}

func (m *Events) QueryMetricSeries(_ context.Context, _, _, _ string, _ evdomain.Granularity, _, _ time.Time) ([]evdomain.MetricPoint, error) {
	return nil, nil
}

func (m *Events) CountedTo(context.Context) (time.Time, error) { return time.Now(), nil }

func (m *Events) StartArchive(_ context.Context, _ time.Time) error { return nil }

func (m *Events) ListArchiveBatch(_ context.Context, before time.Time, _ evdomain.Event, limit int) ([]evdomain.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []evdomain.Event
	for _, e := range m.events {
		if e.OccurredAt.Before(before) && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Events) DeleteArchivedEvents(_ context.Context, app string, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = slices.DeleteFunc(m.events, func(e evdomain.Event) bool { return e.AppID == app && slices.Contains(ids, e.EventID) })
	return nil
}

func (m *Events) ListExposures(_ context.Context, app, env, flagKey string, start, end time.Time) ([]expdomain.Exposure, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []expdomain.Exposure
	for _, e := range m.events {
		if e.AppID != app || e.Env != env || e.Name != evdomain.ExposureEventName {
			continue
		}
		if f, _ := e.Properties["flag"].(string); f != flagKey {
			continue
		}
		if !start.IsZero() && e.OccurredAt.Before(start) {
			continue
		}
		if !end.IsZero() && e.OccurredAt.After(end) {
			continue
		}
		variant, _ := e.Properties["variant"].(string)
		out = append(out, expdomain.Exposure{SubjectID: m.person(e), Variant: variant, ExposedAt: e.OccurredAt})
	}
	return out, nil
}

func (m *Events) ListOutcomes(_ context.Context, app, env string, eventNames []string, start, end time.Time) ([]expdomain.OutcomeEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wanted := map[string]struct{}{}
	for _, n := range eventNames {
		wanted[n] = struct{}{}
	}
	var out []expdomain.OutcomeEvent
	for _, e := range m.events {
		if e.AppID != app || e.Env != env {
			continue
		}
		if _, ok := wanted[e.Name]; !ok {
			continue
		}
		if !start.IsZero() && e.OccurredAt.Before(start) {
			continue
		}
		if !end.IsZero() && e.OccurredAt.After(end) {
			continue
		}
		var v float64
		hasVal := false
		if e.Value != nil {
			v = *e.Value
			hasVal = true
		}
		out = append(out, expdomain.OutcomeEvent{SubjectID: m.person(e), EventName: e.Name, Value: v, HasValue: hasVal, OccurredAt: e.OccurredAt})
	}
	return out, nil
}
