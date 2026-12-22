package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/luminyra/cask"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	domain "github.com/luminyra/mast/internal/domain/events"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
)

// EventStore implements application/events.Store and application/experiments.ExposureEventReader.
type EventStore struct{ db *cask.DB }

var (
	_ appevents.Store            = (*EventStore)(nil)
	_ appexp.ExposureEventReader = (*EventStore)(nil)
)

// NewEventStore returns an EventStore backed by db.
func NewEventStore(db *cask.DB) *EventStore { return &EventStore{db: db} }

func (s *EventStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

type schemaRow struct {
	AppID       string    `db:"app_id"`
	Name        string    `db:"name"`
	Description string    `db:"description"`
	Strict      bool      `db:"strict"`
	FieldsJSON  string    `db:"fields_json"`
	UpdatedAt   time.Time `db:"updated_at"`
}

func (r schemaRow) toDomain() (domain.Schema, error) {
	var fields []domain.Field
	if err := json.Unmarshal([]byte(r.FieldsJSON), &fields); err != nil {
		return domain.Schema{}, err
	}
	return domain.Schema{
		AppID:       r.AppID,
		Name:        r.Name,
		Description: r.Description,
		Strict:      r.Strict,
		Fields:      fields,
		UpdatedAt:   r.UpdatedAt.UTC(),
	}, nil
}

func (s *EventStore) UpsertSchema(ctx context.Context, sc domain.Schema) error {
	b, err := json.Marshal(sc.Fields)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO event_schemas (app_id, name, description, strict, fields_json, updated_at)
		VALUES (@app, @name, @desc, @strict, @fields::jsonb, @at)
		ON CONFLICT (app_id, name) DO UPDATE SET
			description = EXCLUDED.description,
			strict = EXCLUDED.strict,
			fields_json = EXCLUDED.fields_json,
			updated_at = EXCLUDED.updated_at`,
		cask.Args{"app": sc.AppID, "name": sc.Name, "desc": sc.Description, "strict": sc.Strict, "fields": string(b), "at": sc.UpdatedAt})
	return err
}

func (s *EventStore) GetSchema(ctx context.Context, appID, name string) (domain.Schema, bool, error) {
	row, err := s.db.Get[schemaRow](ctx, `
		SELECT app_id, name, description, strict, fields_json::text, updated_at
		FROM event_schemas WHERE app_id = @app AND name = @name`,
		cask.Args{"app": appID, "name": name})
	if errors.Is(err, cask.ErrNotFound) {
		return domain.Schema{}, false, nil
	}
	if err != nil {
		return domain.Schema{}, false, err
	}
	sc, err := row.toDomain()
	return sc, err == nil, err
}

func (s *EventStore) ListSchemas(ctx context.Context, appID string) ([]domain.Schema, error) {
	rows, err := s.db.List[schemaRow](ctx, `
		SELECT app_id, name, description, strict, fields_json::text, updated_at
		FROM event_schemas WHERE app_id = @app ORDER BY name`,
		cask.Args{"app": appID})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Schema, 0, len(rows))
	for _, r := range rows {
		sc, err := r.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, nil
}

func (s *EventStore) DeleteSchema(ctx context.Context, appID, name string) (bool, error) {
	res, err := s.db.Exec(ctx, `DELETE FROM event_schemas WHERE app_id = @app AND name = @name`,
		cask.Args{"app": appID, "name": name})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *EventStore) InsertEvents(ctx context.Context, batch []domain.Event) (int, int, error) {
	accepted, deduplicated := 0, 0
	for _, ev := range batch {
		props := "{}"
		if len(ev.Properties) > 0 {
			b, err := json.Marshal(ev.Properties)
			if err != nil {
				return accepted, deduplicated, err
			}
			props = string(b)
		}
		var val sql.NullFloat64
		if ev.Value != nil {
			val = sql.NullFloat64{Float64: *ev.Value, Valid: true}
		}
		res, err := s.db.Exec(ctx, `
			INSERT INTO events (app_id, event_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json, occurred_at, received_at)
			VALUES (@app, @id, @env, @name, @subj, @anon, @org, @src, @val, @props::jsonb, @occ, @rec)
			ON CONFLICT (app_id, event_id) DO NOTHING`,
			cask.Args{
				"app": ev.AppID, "id": ev.EventID, "env": ev.Env, "name": ev.Name,
				"subj": ev.SubjectID, "anon": ev.AnonymousID, "org": ev.OrgID, "src": ev.Source,
				"val": val, "props": props, "occ": ev.OccurredAt, "rec": ev.ReceivedAt,
			})
		if err != nil {
			return accepted, deduplicated, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return accepted, deduplicated, err
		}
		if n == 1 {
			accepted++
		} else {
			deduplicated++
		}
	}
	return accepted, deduplicated, nil
}

func (s *EventStore) RecordIngestErrors(ctx context.Context, errs []domain.IngestError) error {
	for _, e := range errs {
		payload := e.PayloadJSON
		if payload == "" {
			payload = "{}"
		}
		if _, err := s.db.Exec(ctx, `
			INSERT INTO ingest_errors (id, app_id, event_id, event_name, reason, payload_json, occurred_at)
			VALUES (@id, @app, @evid, @name, @reason, @payload::jsonb, @at)`,
			cask.Args{"id": e.ID, "app": e.AppID, "evid": e.EventID, "name": e.EventName, "reason": e.Reason, "payload": payload, "at": e.OccurredAt}); err != nil {
			return err
		}
	}
	return nil
}

func (s *EventStore) UpsertAlias(ctx context.Context, a domain.Alias) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO identity_aliases (app_id, anonymous_id, subject_id, created_at)
		VALUES (@app, @anon, @subj, @at)
		ON CONFLICT (app_id, anonymous_id) DO UPDATE SET subject_id = EXCLUDED.subject_id`,
		cask.Args{"app": a.AppID, "anon": a.AnonymousID, "subj": a.SubjectID, "at": a.CreatedAt})
	return err
}

func (s *EventStore) ResolveAlias(ctx context.Context, appID, anonymousID string) (string, bool, error) {
	type row struct {
		SubjectID string `db:"subject_id"`
	}
	r, err := s.db.Get[row](ctx, `
		SELECT subject_id FROM identity_aliases WHERE app_id = @app AND anonymous_id = @anon`,
		cask.Args{"app": appID, "anon": anonymousID})
	if errors.Is(err, cask.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return r.SubjectID, true, nil
}

type eventRow struct {
	EventID        string          `db:"event_id"`
	AppID          string          `db:"app_id"`
	Env            string          `db:"env"`
	Name           string          `db:"name"`
	SubjectID      string          `db:"subject_id"`
	AnonymousID    string          `db:"anonymous_id"`
	OrgID          string          `db:"org_id"`
	Source         string          `db:"source"`
	Value          sql.NullFloat64 `db:"value"`
	PropertiesJSON string          `db:"properties_json"`
	OccurredAt     time.Time       `db:"occurred_at"`
	ReceivedAt     time.Time       `db:"received_at"`
}

func (r eventRow) toDomain() (domain.Event, error) {
	var props map[string]any
	if r.PropertiesJSON != "" {
		if err := json.Unmarshal([]byte(r.PropertiesJSON), &props); err != nil {
			return domain.Event{}, err
		}
	}
	var val *float64
	if r.Value.Valid {
		v := r.Value.Float64
		val = &v
	}
	return domain.Event{
		EventID:     r.EventID,
		AppID:       r.AppID,
		Env:         r.Env,
		Name:        r.Name,
		SubjectID:   r.SubjectID,
		AnonymousID: r.AnonymousID,
		OrgID:       r.OrgID,
		Source:      r.Source,
		Value:       val,
		Properties:  props,
		OccurredAt:  r.OccurredAt.UTC(),
		ReceivedAt:  r.ReceivedAt.UTC(),
	}, nil
}

func (s *EventStore) ListRecentEvents(ctx context.Context, appID, env, name, subjectID string, limit int) ([]domain.Event, error) {
	rows, err := s.db.List[eventRow](ctx, `
		SELECT event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json::text, occurred_at, received_at
		FROM events
		WHERE app_id = @app
		  AND (@env = '' OR env = @env)
		  AND (@name = '' OR name = @name)
		  AND (@subj = '' OR subject_id = @subj OR anonymous_id = @subj)
		ORDER BY occurred_at DESC LIMIT @lim`,
		cask.Args{"app": appID, "env": env, "name": name, "subj": subjectID, "lim": limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Event, 0, len(rows))
	for _, r := range rows {
		ev, err := r.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

type ingestErrRow struct {
	ID          string    `db:"id"`
	AppID       string    `db:"app_id"`
	EventID     string    `db:"event_id"`
	EventName   string    `db:"event_name"`
	Reason      string    `db:"reason"`
	PayloadJSON string    `db:"payload_json"`
	OccurredAt  time.Time `db:"occurred_at"`
}

func (s *EventStore) ListIngestErrors(ctx context.Context, appID string, limit int) ([]domain.IngestError, error) {
	rows, err := s.db.List[ingestErrRow](ctx, `
		SELECT id, app_id, event_id, event_name, reason, payload_json::text, occurred_at
		FROM ingest_errors WHERE app_id = @app
		ORDER BY occurred_at DESC LIMIT @lim`,
		cask.Args{"app": appID, "lim": limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.IngestError, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.IngestError{
			ID:          r.ID,
			AppID:       r.AppID,
			EventID:     r.EventID,
			EventName:   r.EventName,
			Reason:      r.Reason,
			PayloadJSON: r.PayloadJSON,
			OccurredAt:  r.OccurredAt.UTC(),
		})
	}
	return out, nil
}

// RollupRange aggregates the events of [from, to) by hour and by day. It
// starts at the beginning of from's bucket: a bucket is written whole, so
// one counted in part would lose what came before from.
func (s *EventStore) RollupRange(ctx context.Context, from, to time.Time) (int64, error) {
	var total int64
	for _, g := range []domain.Granularity{domain.GranularityHour, domain.GranularityDay} {
		trunc, start := "hour", from.UTC().Truncate(time.Hour)
		if g == domain.GranularityDay {
			trunc, start = "day", from.UTC().Truncate(24*time.Hour)
		}
		res, err := s.db.Exec(ctx, `
			INSERT INTO metric_rollups (app_id, env, event_name, granularity, bucket, event_count, unique_subjects, value_sum)
			SELECT
				e.app_id,
				e.env,
				e.name,
				@gran,
				date_trunc('`+trunc+`', e.occurred_at, 'UTC'),
				COUNT(*),
				COUNT(DISTINCT COALESCE(NULLIF(e.subject_id, ''), a.subject_id, e.anonymous_id)),
				COALESCE(SUM(e.value), 0)
			FROM events e
			LEFT JOIN identity_aliases a ON a.app_id = e.app_id AND a.anonymous_id = e.anonymous_id
			WHERE e.occurred_at >= @from AND e.occurred_at < @to
			GROUP BY e.app_id, e.env, e.name, date_trunc('`+trunc+`', e.occurred_at, 'UTC')
			ON CONFLICT (app_id, env, event_name, granularity, bucket) DO UPDATE SET
				event_count = EXCLUDED.event_count,
				unique_subjects = EXCLUDED.unique_subjects,
				value_sum = EXCLUDED.value_sum`,
			cask.Args{"gran": string(g), "from": start, "to": to})
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}

type metricRow struct {
	Bucket         time.Time `db:"bucket"`
	Count          int64     `db:"event_count"`
	UniqueSubjects int64     `db:"unique_subjects"`
	ValueSum       float64   `db:"value_sum"`
}

func (s *EventStore) QueryMetricSeries(ctx context.Context, appID, env, eventName string, g domain.Granularity, start, end time.Time) ([]domain.MetricPoint, error) {
	rows, err := s.db.List[metricRow](ctx, `
		SELECT bucket, event_count, unique_subjects, value_sum
		FROM metric_rollups
		WHERE app_id = @app AND env = @env AND event_name = @name AND granularity = @gran
		  AND bucket >= @start AND bucket <= @end
		ORDER BY bucket ASC`,
		cask.Args{"app": appID, "env": env, "name": eventName, "gran": string(g), "start": start, "end": end})
	if err != nil {
		return nil, err
	}
	out := make([]domain.MetricPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.MetricPoint{
			Bucket:         r.Bucket.UTC(),
			Count:          r.Count,
			UniqueSubjects: r.UniqueSubjects,
			ValueSum:       r.ValueSum,
		})
	}
	return out, nil
}

func (s *EventStore) ListArchiveBatch(ctx context.Context, before time.Time, limit int) ([]domain.Event, error) {
	rows, err := s.db.List[eventRow](ctx, `
		SELECT event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json::text, occurred_at, received_at
		FROM events WHERE occurred_at < @before
		ORDER BY occurred_at ASC LIMIT @lim`,
		cask.Args{"before": before, "lim": limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Event, 0, len(rows))
	for _, r := range rows {
		ev, err := r.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

func (s *EventStore) DeleteArchivedEvents(ctx context.Context, appID string, eventIDs []string) error {
	for _, id := range eventIDs {
		if _, err := s.db.Exec(ctx, `DELETE FROM events WHERE app_id = @app AND event_id = @id`,
			cask.Args{"app": appID, "id": id}); err != nil {
			return err
		}
	}
	return nil
}

// ListExposures reads $mast.exposure events for flagKey, resolving anonymous IDs via identity_aliases.
func (s *EventStore) ListExposures(ctx context.Context, appID, env, flagKey string, start, end time.Time) ([]expdomain.Exposure, error) {
	type expRow struct {
		Subject   string    `db:"subject"`
		Variant   string    `db:"variant"`
		ExposedAt time.Time `db:"occurred_at"`
	}
	rows, err := s.db.List[expRow](ctx, `
		SELECT
			COALESCE(NULLIF(e.subject_id, ''), a.subject_id, e.anonymous_id) AS subject,
			COALESCE(e.properties_json->>'variant', '') AS variant,
			e.occurred_at
		FROM events e
		LEFT JOIN identity_aliases a ON a.app_id = e.app_id AND a.anonymous_id = e.anonymous_id
		WHERE e.app_id = @app AND e.env = @env AND e.name = @exp_name
		  AND e.properties_json->>'flag' = @flag
		  AND (@has_start = false OR e.occurred_at >= @start)
		  AND (@has_end = false OR e.occurred_at <= @end)
		ORDER BY e.occurred_at ASC`,
		cask.Args{
			"app": appID, "env": env, "exp_name": domain.ExposureEventName, "flag": flagKey,
			"has_start": !start.IsZero(), "start": start,
			"has_end": !end.IsZero(), "end": end,
		})
	if err != nil {
		return nil, err
	}
	out := make([]expdomain.Exposure, 0, len(rows))
	for _, r := range rows {
		out = append(out, expdomain.Exposure{
			SubjectID: r.Subject,
			Variant:   r.Variant,
			ExposedAt: r.ExposedAt.UTC(),
		})
	}
	return out, nil
}

// ListOutcomes reads outcome events for eventNames, resolving anonymous IDs via identity_aliases.
func (s *EventStore) ListOutcomes(ctx context.Context, appID, env string, eventNames []string, start, end time.Time) ([]expdomain.OutcomeEvent, error) {
	if len(eventNames) == 0 {
		return nil, nil
	}
	type outRow struct {
		Subject    string          `db:"subject"`
		Name       string          `db:"name"`
		Value      sql.NullFloat64 `db:"value"`
		OccurredAt time.Time       `db:"occurred_at"`
	}
	var out []expdomain.OutcomeEvent
	for _, name := range eventNames {
		rows, err := s.db.List[outRow](ctx, `
			SELECT
				COALESCE(NULLIF(e.subject_id, ''), a.subject_id, e.anonymous_id) AS subject,
				e.name,
				e.value,
				e.occurred_at
			FROM events e
			LEFT JOIN identity_aliases a ON a.app_id = e.app_id AND a.anonymous_id = e.anonymous_id
			WHERE e.app_id = @app AND e.env = @env AND e.name = @name
			  AND (@has_start = false OR e.occurred_at >= @start)
			  AND (@has_end = false OR e.occurred_at <= @end)
			ORDER BY e.occurred_at ASC`,
			cask.Args{
				"app": appID, "env": env, "name": name,
				"has_start": !start.IsZero(), "start": start,
				"has_end": !end.IsZero(), "end": end,
			})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, expdomain.OutcomeEvent{
				SubjectID:  r.Subject,
				EventName:  r.Name,
				Value:      r.Value.Float64,
				HasValue:   r.Value.Valid,
				OccurredAt: r.OccurredAt.UTC(),
			})
		}
	}
	return out, nil
}
