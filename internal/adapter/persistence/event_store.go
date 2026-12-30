package persistence

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	domain "github.com/luminyra/mast/internal/domain/events"
	expdomain "github.com/luminyra/mast/internal/domain/experiments"
)

// EventStore implements application/events.Store and application/experiments.ExposureEventReader.
type EventStore struct {
	db *cask.DB
	// erasureKey is the secret of the erasure_key table, once it was read.
	erasureKey atomic.Pointer[[]byte]
}

var (
	_ appevents.Store            = (*EventStore)(nil)
	_ appexp.ExposureEventReader = (*EventStore)(nil)
)

// NewEventStore returns an EventStore backed by db.
func NewEventStore(db *cask.DB) *EventStore { return &EventStore{db: db} }

func (s *EventStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

func (s *EventStore) Snapshot(ctx context.Context, fn func(context.Context) error) error {
	return s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, fn)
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

// person is whom an event e counts for, with links joined: its user, the one
// that its anonymous ID was linked to after it arrived, or else that
// anonymous ID, marked as such so that it is no user's. A user being deleted
// counts as what their events get, wherever that has got to: the events still
// to be changed and those that were are of one person all along.
const person = `CASE
	WHEN e.subject_id <> '' THEN COALESCE(gone.replacement, e.subject_id)
	WHEN e.received_at <= v.linked_at THEN v.subject
	ELSE COALESCE('` + domain.AnonymousPrefix + `' || v.replacement, a.subject_id, '` + domain.AnonymousPrefix + `' || e.anonymous_id)
END`

// links joins to events e the link of their anonymous ID. One that came after
// the link without the user's token is not theirs: anybody could have sent it.
const links = `LEFT JOIN identity_aliases a ON a.app_id = e.app_id AND a.anonymous_id = e.anonymous_id AND e.received_at <= a.created_at
	LEFT JOIN erasures gone ON gone.app_id = e.app_id AND gone.subject_id = e.subject_id
	LEFT JOIN erasure_visitors v ON v.app_id = e.app_id AND v.anonymous_id = e.anonymous_id AND e.received_at > v.since AND e.received_at <= v.until`

// newEvent is an event on its way into the events table.
type newEvent struct {
	EventID     string         `json:"event_id"`
	AppID       string         `json:"app_id"`
	Env         string         `json:"env"`
	Name        string         `json:"name"`
	SubjectID   string         `json:"subject_id"`
	AnonymousID string         `json:"anonymous_id"`
	OrgID       string         `json:"org_id"`
	Source      string         `json:"source"`
	Value       *float64       `json:"value"`
	Properties  map[string]any `json:"properties_json"`
	OccurredAt  time.Time      `json:"occurred_at"`
	ReceivedAt  time.Time      `json:"received_at"`
}

// InsertEvents inserts batch in one statement. Rows go in by ID, so that two
// transactions with the same events wait for each other in the same order.
func (s *EventStore) InsertEvents(ctx context.Context, batch []domain.Event) ([]domain.Event, error) {
	rows := make([]newEvent, len(batch))
	for i, ev := range batch {
		rows[i] = newEvent(ev)
		if ev.Properties == nil {
			rows[i].Properties = map[string]any{}
		}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	type key struct {
		AppID   string `db:"app_id"`
		EventID string `db:"event_id"`
	}
	inserted, err := s.db.List[key](ctx, `
		INSERT INTO events (app_id, event_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json, occurred_at, received_at)
		SELECT app_id, event_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json, occurred_at, received_at
		FROM json_to_recordset(@rows::json) AS r (
			app_id text, event_id text, env text, name text, subject_id text, anonymous_id text, org_id text, source text,
			value double precision, properties_json jsonb, occurred_at timestamptz, received_at timestamptz)
		ORDER BY app_id, event_id
		ON CONFLICT (app_id, event_id) DO NOTHING
		RETURNING app_id, event_id`,
		cask.Args{"rows": string(b)})
	if err != nil {
		return nil, err
	}
	fresh := make(map[key]bool, len(inserted))
	for _, k := range inserted {
		fresh[k] = true
	}
	out := make([]domain.Event, 0, len(inserted))
	for _, ev := range batch {
		if k := (key{ev.AppID, ev.EventID}); fresh[k] {
			delete(fresh, k) // a batch may hold an event twice
			out = append(out, ev)
		}
	}
	return out, nil
}

func (s *EventStore) RecordIngestErrors(ctx context.Context, errs []domain.IngestError) error {
	type row struct {
		ID         string    `json:"id"`
		AppID      string    `json:"app_id"`
		EventID    string    `json:"event_id"`
		EventName  string    `json:"event_name"`
		Reason     string    `json:"reason"`
		Payload    string    `json:"payload"`
		OccurredAt time.Time `json:"occurred_at"`
	}
	rows := make([]row, len(errs))
	for i, e := range errs {
		rows[i] = row{e.ID, e.AppID, e.EventID, e.EventName, e.Reason, cmp.Or(e.PayloadJSON, "{}"), e.OccurredAt}
	}
	b, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO ingest_errors (id, app_id, event_id, event_name, reason, payload_json, occurred_at)
		SELECT id, app_id, event_id, event_name, reason, payload::jsonb, occurred_at
		FROM json_to_recordset(@rows::json) AS r (
			id text, app_id text, event_id text, event_name text, reason text, payload text, occurred_at timestamptz)`,
		cask.Args{"rows": string(b)})
	return err
}

func (s *EventStore) UpsertAlias(ctx context.Context, a domain.Alias) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO identity_aliases (app_id, anonymous_id, subject_id, created_at)
		VALUES (@app, @anon, @subj, @at)
		ON CONFLICT (app_id, anonymous_id) DO UPDATE SET subject_id = EXCLUDED.subject_id`,
		cask.Args{"app": a.AppID, "anon": a.AnonymousID, "subj": a.SubjectID, "at": a.CreatedAt})
	return err
}

func (s *EventStore) ClaimAlias(ctx context.Context, a domain.Alias) (bool, error) {
	res, err := s.db.Exec(ctx, `
		INSERT INTO identity_aliases (app_id, anonymous_id, subject_id, created_at)
		VALUES (@app, @anon, @subj, @at)
		ON CONFLICT (app_id, anonymous_id) DO UPDATE SET subject_id = EXCLUDED.subject_id
		WHERE identity_aliases.subject_id = EXCLUDED.subject_id`,
		cask.Args{"app": a.AppID, "anon": a.AnonymousID, "subj": a.SubjectID, "at": a.CreatedAt})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *EventStore) ResolveAliases(ctx context.Context, appID string, anonymousIDs []string) (map[string]string, error) {
	type row struct {
		AnonymousID string `db:"anonymous_id"`
		SubjectID   string `db:"subject_id"`
	}
	rows, err := s.db.List[row](ctx, `
		SELECT anonymous_id, subject_id FROM identity_aliases
		WHERE app_id = @app AND anonymous_id IN (@anons)`,
		cask.Args{"app": appID, "anons": anonymousIDs})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.AnonymousID] = r.SubjectID
	}
	return out, nil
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

func (s *EventStore) ListRecentEvents(ctx context.Context, appID, env, name, subjectID string, before appevents.Position, limit int) ([]domain.Event, error) {
	anonymousID, anonymous := strings.CutPrefix(subjectID, domain.AnonymousPrefix)
	if anonymous = anonymous && anonymousID != ""; anonymous {
		subjectID = ""
	}
	rows, err := s.db.List[eventRow](ctx, `
		SELECT event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json::text, occurred_at, received_at
		FROM events
		WHERE app_id = @app
		  AND (@env = '' OR env = @env)
		  AND (@name = '' OR name = @name)
		  AND (@subj = '' OR subject_id = @subj)
		  AND (NOT @anonymous OR anonymous_id = @anon)
		  AND (occurred_at, event_id) < (@at, @id)
		ORDER BY occurred_at DESC, event_id DESC LIMIT @lim`,
		cask.Args{"at": before.At, "id": before.ID, "app": appID, "env": env, "name": name, "subj": subjectID, "anonymous": anonymous, "anon": anonymousID, "lim": limit})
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

func (s *EventStore) ListIngestErrors(ctx context.Context, appID string, before appevents.Position, limit int) ([]domain.IngestError, error) {
	rows, err := s.db.List[ingestErrRow](ctx, `
		SELECT id, app_id, event_id, event_name, reason, payload_json::text, occurred_at
		FROM ingest_errors WHERE app_id = @app AND (occurred_at, id) < (@at, @id)
		ORDER BY occurred_at DESC, id DESC LIMIT @lim`,
		cask.Args{"at": before.At, "id": before.ID, "app": appID, "lim": limit})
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

func (s *EventStore) DeleteIngestErrors(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM ingest_errors WHERE occurred_at < @before`, cask.Args{"before": before})
	return err
}

// rollupOverlap is how far before the last rollup's start the next one looks
// for events, for those whose transaction was still open or whose replica's
// clock was behind.
const rollupOverlap = 2 * time.Minute

type bucketRow struct {
	AppID  string    `db:"app_id"`
	Env    string    `db:"env"`
	Name   string    `db:"name"`
	Bucket time.Time `db:"bucket"`
}

// RollUp counts the buckets of g that events reached since the last RollUp,
// each of them whole, and returns how many there were. Buckets are cut in
// UTC. One that began before the archived events is left as it is, since its
// events may be gone.
//
// What arrived in the current hour or day comes first. A backlog, such as
// all of history on the first run, follows one hour or day of arrivals at a
// time, with the progress kept after each. It gets a 120th of an hour or
// day, so that the current one is soon counted again; the next run goes on.
//
// A bucket whose events PostgreSQL cannot count is passed over, for it would
// be so every time and hold up those of all apps. RollUp goes on as without it,
// and returns an error in the end.
func (s *EventStore) RollUp(ctx context.Context, g domain.Granularity, now time.Time) (int, error) {
	unit, length := "hour", time.Hour
	if g == domain.GranularityDay {
		unit, length = "day", 24*time.Hour
	}
	job := "rollup." + unit
	from, err := s.arrivalsFrom(ctx, job)
	if err != nil {
		return 0, err
	}
	current := now.UTC().Truncate(length)
	if from.IsZero() || from.After(current) {
		current = from
	}
	var passed passedOver
	n, err := s.rollUpArrivals(ctx, g, unit, length, current, now.Add(rollupOverlap), &passed)
	if err != nil {
		return n, errors.Join(err, passed.err())
	}
	for started := time.Now(); from.Before(current); {
		if time.Since(started) > length/120 {
			return n, passed.err()
		}
		to := from.UTC().Truncate(length).Add(length)
		m, err := s.rollUpArrivals(ctx, g, unit, length, from, to, &passed)
		n += m
		if err != nil {
			return n, errors.Join(err, passed.err())
		}
		if from = to; from.Before(current) {
			if err := s.setProgress(ctx, job, from.Add(rollupOverlap)); err != nil {
				return n, errors.Join(err, passed.err())
			}
		}
	}
	return n, errors.Join(s.setProgress(ctx, job, now), passed.err())
}

// passedOver is how many buckets a RollUp did not count, and why not the first.
type passedOver struct {
	buckets int
	first   error
}

func (p *passedOver) add(b bucketRow, err error) {
	if p.buckets++; p.first == nil {
		p.first = fmt.Errorf("%q in %s of %s from %s: %w", b.Name, b.Env, b.AppID, b.Bucket.UTC().Format(time.RFC3339), err)
	}
}

func (p *passedOver) err() error {
	if p.first == nil {
		return nil
	}
	return fmt.Errorf("%d buckets cannot be counted and are passed over, the first of them %w", p.buckets, p.first)
}

// uncountable reports whether err is about what the rows hold, and not about
// the database or the connection, which may do the next time: a data exception
// or a limit of PostgreSQL's.
func uncountable(err error) bool {
	state, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err)
	return ok && (strings.HasPrefix(state.SQLState(), "22") || strings.HasPrefix(state.SQLState(), "54"))
}

// arrivalsFrom returns when the first event may have arrived that job has
// not counted, or the zero time when there are no events.
func (s *EventStore) arrivalsFrom(ctx context.Context, job string) (time.Time, error) {
	done, err := s.progress(ctx, job)
	if err != nil {
		return time.Time{}, err
	}
	if !done.IsZero() {
		return done.Add(-rollupOverlap), nil
	}
	// Finding the first arrival would read every event. None arrived much
	// before it occurred, by which there is an index.
	first, err := s.db.Get[cask.Time](ctx, `SELECT min(occurred_at) FROM events`, cask.Args{})
	if err != nil || first.IsZero() {
		return time.Time{}, err
	}
	return first.Add(-domain.MaxClockFutureSkew), nil
}

// rollUpArrivals counts the buckets that the events of [from, to) reached,
// the latest first, and adds to passed those that cannot be counted.
func (s *EventStore) rollUpArrivals(ctx context.Context, g domain.Granularity, unit string, length time.Duration, from, to time.Time, passed *passedOver) (int, error) {
	buckets, err := s.db.List[bucketRow](ctx, `
		SELECT DISTINCT app_id, env, name, date_trunc(@unit, occurred_at, 'UTC') AS bucket
		FROM events WHERE received_at >= @from AND received_at < @to
		ORDER BY bucket DESC`,
		cask.Args{"unit": unit, "from": from, "to": to})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, b := range buckets {
		switch err := s.rollUpBucket(ctx, g, b, length); {
		case err == nil:
			n++
		case uncountable(err):
			passed.add(b, err)
		default:
			return n, err
		}
	}
	return n, nil
}

// rollUpBucket counts one bucket. Grouping by person before counting takes a
// hash table, where COUNT(DISTINCT) sorts every event. Only the archive takes
// events away, so fewer than were counted before are what it left, and the
// earlier count stands. A value beyond MaxValue, which an older mast took, is
// left out of the sum.
func (s *EventStore) rollUpBucket(ctx context.Context, g domain.Granularity, b bucketRow, length time.Duration) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, `SET LOCAL work_mem = '64MB'`); err != nil {
			return err
		}
		_, err := s.db.Exec(ctx, `
			INSERT INTO metric_rollups (app_id, env, event_name, granularity, bucket, event_count, unique_subjects, value_sum)
			SELECT @app, @env, @name, @gran, @from, SUM(p.events), COUNT(*), COALESCE(SUM(p.value), 0)
			FROM (
				SELECT COUNT(*) AS events, SUM(e.value) FILTER (WHERE abs(e.value) <= @max) AS value
				FROM events e
				`+links+`
				WHERE e.app_id = @app AND e.env = @env AND e.name = @name
				  AND e.occurred_at >= @from AND e.occurred_at < @to
				  AND NOT EXISTS (SELECT 1 FROM job_progress WHERE job = 'archive' AND done_to > @from)
				GROUP BY `+person+`
			) p
			HAVING COUNT(*) > 0
			ON CONFLICT (app_id, env, event_name, granularity, bucket) DO UPDATE SET
				event_count = EXCLUDED.event_count,
				unique_subjects = EXCLUDED.unique_subjects,
				value_sum = EXCLUDED.value_sum
			WHERE metric_rollups.event_count <= EXCLUDED.event_count`,
			cask.Args{"app": b.AppID, "env": b.Env, "name": b.Name, "gran": string(g), "from": b.Bucket, "to": b.Bucket.Add(length), "max": domain.MaxValue})
		return err
	})
}

// progress returns how far job got, or the zero time before its first run.
func (s *EventStore) progress(ctx context.Context, job string) (time.Time, error) {
	type row struct {
		DoneTo time.Time `db:"done_to"`
	}
	r, err := s.db.Get[row](ctx, `SELECT done_to FROM job_progress WHERE job = @job`, cask.Args{"job": job})
	if errors.Is(err, cask.ErrNotFound) {
		return time.Time{}, nil
	}
	return r.DoneTo, err
}

func (s *EventStore) setProgress(ctx context.Context, job string, to time.Time) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO job_progress (job, done_to) VALUES (@job, @to)
		ON CONFLICT (job) DO UPDATE SET done_to = GREATEST(job_progress.done_to, EXCLUDED.done_to)`,
		cask.Args{"job": job, "to": to})
	return err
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

func (s *EventStore) CountedTo(ctx context.Context) (time.Time, error) {
	hours, err := s.progress(ctx, "rollup.hour")
	if err != nil {
		return time.Time{}, err
	}
	days, err := s.progress(ctx, "rollup.day")
	if err != nil {
		return time.Time{}, err
	}
	if days.Before(hours) {
		return days, nil
	}
	return hours, nil
}

func (s *EventStore) StartArchive(ctx context.Context, before time.Time) error {
	return s.setProgress(ctx, "archive", before)
}

func (s *EventStore) ListArchiveBatch(ctx context.Context, before time.Time, after domain.Event, limit int) ([]domain.Event, error) {
	rows, err := s.db.List[eventRow](ctx, `
		SELECT event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json::text, occurred_at, received_at
		FROM events e
		WHERE occurred_at < @before AND (occurred_at, app_id, event_id) > (@at, @app, @id)
		  AND NOT EXISTS (
			SELECT 1 FROM experiments x
			WHERE x.app_id = e.app_id AND x.env = e.env AND x.state IN ('running', 'paused') AND x.started_at <= e.occurred_at
			  AND (x.primary_json->>'eventName' = e.name
			    OR x.guardrails_json @> jsonb_build_array(jsonb_build_object('eventName', e.name))
			    OR (e.name = @exposure AND x.flag_key = e.properties_json->>'flag')))
		ORDER BY occurred_at, app_id, event_id LIMIT @lim`,
		cask.Args{"before": before, "at": after.OccurredAt, "app": after.AppID, "id": after.EventID, "exposure": domain.ExposureEventName, "lim": limit})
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
	ids, err := json.Marshal(eventIDs)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		DELETE FROM events WHERE app_id = @app
		  AND event_id = ANY (ARRAY(SELECT json_array_elements_text(@ids::json)))`,
		cask.Args{"app": appID, "ids": string(ids)})
	return err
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
			`+person+` AS subject,
			COALESCE(e.properties_json->>'variant', '') AS variant,
			e.occurred_at
		FROM events e
		`+links+`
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
// One with a value beyond MaxValue, which an older mast took, is left out.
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
				`+person+` AS subject,
				e.name,
				e.value,
				e.occurred_at
			FROM events e
			`+links+`
			WHERE e.app_id = @app AND e.env = @env AND e.name = @name
			  AND (e.value IS NULL OR abs(e.value) <= @max)
			  AND (@has_start = false OR e.occurred_at >= @start)
			  AND (@has_end = false OR e.occurred_at <= @end)
			ORDER BY e.occurred_at ASC`,
			cask.Args{
				"app": appID, "env": env, "name": name, "max": domain.MaxValue,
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

// ofApps are the tables that have something of an app besides the settings, which
// go with the row of the app. Those that lead to others come last.
var ofApps = []string{
	"events", "metric_rollups", "ingest_errors", "identity_aliases", "flag_kills", "flag_instances", "flag_drafts", "flag_releases", "event_schemas",
	"experiment_results", "experiments", "erasure_visitors", "erasure_scans", "erasures", "erased_identities",
}

// EmptyApp implements appevents.Store.
func (s *EventStore) EmptyApp(ctx context.Context, appID string, limit int) (int, error) {
	for _, table := range ofApps {
		//nolint:gosec // table is one of the constants above
		res, err := s.db.Exec(ctx, `DELETE FROM `+table+` WHERE ctid = ANY (ARRAY(SELECT ctid FROM `+table+` WHERE app_id = @app
			AND NOT EXISTS (SELECT 1 FROM apps WHERE app_id = @app) LIMIT @limit))`, cask.Args{"app": appID, "limit": limit})
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			return int(n), err
		}
	}
	return 0, nil
}
