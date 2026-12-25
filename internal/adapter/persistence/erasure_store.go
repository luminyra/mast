package persistence

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/luminyra/cask"
	appevents "github.com/luminyra/mast/internal/application/events"
	domain "github.com/luminyra/mast/internal/domain/events"
)

// The tables of dove's outbox and of hail's queue, which hold what mast has
// yet to send, and for a while what it sent.
const (
	OutboxTable  = "mast_events_outbox"
	WebhookTable = "mast_webhooks"
)

func (s *EventStore) LockIdentities(ctx context.Context, appID string, deleting bool) error {
	lock := "pg_advisory_xact_lock_shared"
	if deleting {
		lock = "pg_advisory_xact_lock"
	}
	_, err := s.db.Exec(ctx, `SELECT `+lock+`(hashtextextended('mast.identities:' || @app, 0))`, cask.Args{"app": appID})
	return err
}

// digest is what the database keeps of an ID that was deleted. The key is in
// the same database: who has both can ask whether an ID was deleted, one by
// one, and learns no more than that.
func (s *EventStore) digest(ctx context.Context, kind, id string) (string, error) {
	key := s.erasureKey.Load()
	if key == nil {
		b, err := s.db.Get[[]byte](ctx, `SELECT secret FROM erasure_key`, cask.Args{})
		if err != nil {
			return "", err
		}
		key = &b
		s.erasureKey.Store(key)
	}
	mac := hmac.New(sha256.New, *key)
	mac.Write([]byte(kind + "\x00" + id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

const (
	userDigest    = "user"
	visitorDigest = "visitor"
)

func (s *EventStore) ErasedIdentities(ctx context.Context, appID string, users, anonymousIDs []string) (erasedUsers, erasedVisitors map[string]time.Time, err error) {
	type identity struct{ kind, id string }
	of := make(map[string]identity, len(users)+len(anonymousIDs))
	digests := make([]string, 0, len(users)+len(anonymousIDs))
	for kind, ids := range map[string][]string{userDigest: users, visitorDigest: anonymousIDs} {
		for _, id := range ids {
			d, err := s.digest(ctx, kind, id)
			if err != nil {
				return nil, nil, err
			}
			of[d] = identity{kind, id}
			digests = append(digests, d)
		}
	}
	if len(digests) == 0 {
		return nil, nil, nil
	}
	list, err := json.Marshal(digests)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.db.List[struct {
		Digest   string    `db:"digest"`
		ErasedAt time.Time `db:"erased_at"`
	}](ctx, `
		SELECT digest, erased_at FROM erased_identities
		WHERE app_id = @app AND digest = ANY (ARRAY(SELECT json_array_elements_text(@digests::json)))`,
		cask.Args{"app": appID, "digests": string(list)})
	if err != nil {
		return nil, nil, err
	}
	erasedUsers, erasedVisitors = map[string]time.Time{}, map[string]time.Time{}
	for _, r := range rows {
		if i := of[r.Digest]; i.kind == userDigest {
			erasedUsers[i.id] = r.ErasedAt
		} else {
			erasedVisitors[i.id] = r.ErasedAt
		}
	}
	return erasedUsers, erasedVisitors, nil
}

func (s *EventStore) StartErasure(ctx context.Context, e domain.Erasure) (bool, error) {
	res, err := s.db.Exec(ctx, `
		INSERT INTO erasures (id, app_id, subject_id, replacement, secret, stage, erased_at)
		VALUES (@id, @app, @subj, @repl, @secret, @stage, @at)
		ON CONFLICT (app_id, subject_id) DO NOTHING`,
		cask.Args{"id": e.ID, "app": e.AppID, "subj": e.SubjectID, "repl": e.Replacement, "secret": e.Secret, "stage": appevents.StageWaiting, "at": e.At})
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	aliases, err := s.db.List[struct {
		AnonymousID string    `db:"anonymous_id"`
		CreatedAt   time.Time `db:"created_at"`
	}](ctx, `DELETE FROM identity_aliases WHERE app_id = @app AND subject_id = @subj RETURNING anonymous_id, created_at`,
		cask.Args{"app": e.AppID, "subj": e.SubjectID})
	if err != nil {
		return false, err
	}

	type visitor struct {
		AnonymousID string    `json:"anonymous_id"`
		Replacement string    `json:"replacement"`
		LinkedAt    time.Time `json:"linked_at"`
	}
	type tombstone struct {
		Digest string `json:"digest"`
	}
	user, err := s.digest(ctx, userDigest, e.SubjectID)
	if err != nil {
		return false, err
	}
	gone := []tombstone{{user}}
	// The user's ID may have been reported as an anonymous one, too. That was
	// never linked: it counts as a visitor's.
	visitors := []visitor{{AnonymousID: e.SubjectID, Replacement: domain.NewReplacement()}}
	for _, a := range aliases {
		d, err := s.digest(ctx, visitorDigest, a.AnonymousID)
		if err != nil {
			return false, err
		}
		gone = append(gone, tombstone{d})
		if a.AnonymousID == e.SubjectID {
			visitors[0].LinkedAt = a.CreatedAt
			continue
		}
		visitors = append(visitors, visitor{a.AnonymousID, domain.NewReplacement(), a.CreatedAt})
	}
	goneJSON, err := json.Marshal(gone)
	if err != nil {
		return false, err
	}
	visitorsJSON, err := json.Marshal(visitors)
	if err != nil {
		return false, err
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO erased_identities (app_id, digest, erased_at)
		SELECT @app, digest, @at FROM json_to_recordset(@rows::json) AS r (digest text)
		ON CONFLICT (app_id, digest) DO UPDATE SET erased_at = GREATEST(erased_identities.erased_at, EXCLUDED.erased_at)`,
		cask.Args{"app": e.AppID, "at": e.At, "rows": string(goneJSON)}); err != nil {
		return false, err
	}
	// What came before an earlier deletion of the same anonymous ID is that
	// one's still.
	_, err = s.db.Exec(ctx, `
		INSERT INTO erasure_visitors (erasure_id, app_id, anonymous_id, subject, replacement, since, linked_at, until)
		SELECT @id, @app, r.anonymous_id, @subject, r.replacement,
			COALESCE((SELECT max(v.until) FROM erasure_visitors v WHERE v.app_id = @app AND v.anonymous_id = r.anonymous_id), '0001-01-01T00:00:00Z'),
			r.linked_at, @at
		FROM json_to_recordset(@rows::json) AS r (anonymous_id text, replacement text, linked_at timestamptz)
		ON CONFLICT (app_id, anonymous_id, until) DO NOTHING`,
		cask.Args{"id": e.ID, "app": e.AppID, "subject": e.Replacement, "at": e.At, "rows": string(visitorsJSON)})
	return err == nil, err
}

func (s *EventStore) HasEvent(ctx context.Context, appID, eventID string) (bool, error) {
	return s.db.Get[bool](ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE app_id = @app AND event_id = @id)`, cask.Args{"app": appID, "id": eventID})
}

func (s *EventStore) ErasureApps(ctx context.Context, stages ...string) ([]string, error) {
	return s.db.List[string](ctx, `SELECT app_id FROM erasures WHERE stage IN (@stages) GROUP BY app_id ORDER BY min(erased_at)`, cask.Args{"stages": stages})
}

func (s *EventStore) ErasureStatus(ctx context.Context, appID string) ([]appevents.ErasureCount, error) {
	rows, err := s.db.List[struct {
		Stage  string    `db:"stage"`
		Count  int       `db:"count"`
		Oldest time.Time `db:"oldest"`
	}](ctx, `
		SELECT stage, count(*) AS count, min(erased_at) AS oldest FROM erasures WHERE app_id = @app
		GROUP BY stage ORDER BY oldest`, cask.Args{"app": appID})
	if err != nil {
		return nil, err
	}
	out := make([]appevents.ErasureCount, len(rows))
	for i, r := range rows {
		out[i] = appevents.ErasureCount{Stage: r.Stage, Count: r.Count, Oldest: r.Oldest.UTC()}
	}
	return out, nil
}

func (s *EventStore) SubjectRecords(ctx context.Context, appID string, subjects []string) ([]appevents.SubjectRecord, error) {
	list, err := json.Marshal(subjects)
	if err != nil {
		return nil, err
	}
	among := ""
	if len(subjects) > 0 {
		among = ` AND subject_id = ANY (ARRAY(SELECT json_array_elements_text(@subjects::json)))`
	}
	rows, err := s.db.List[struct {
		ID           string `db:"subject_id"`
		Events       int    `db:"events"`
		AnonymousIDs int    `db:"anonymous_ids"`
	}](ctx, `
		SELECT subject_id, sum(events)::bigint AS events, sum(anonymous_ids)::bigint AS anonymous_ids FROM (
			SELECT subject_id, count(*) AS events, 0 AS anonymous_ids FROM events
			WHERE app_id = @app AND subject_id <> ''`+among+` GROUP BY subject_id
			UNION ALL
			SELECT subject_id, 0, count(*) FROM identity_aliases WHERE app_id = @app`+among+` GROUP BY subject_id
		) stored
		GROUP BY subject_id ORDER BY subject_id`, cask.Args{"app": appID, "subjects": string(list)})
	if err != nil {
		return nil, err
	}
	out := make([]appevents.SubjectRecord, len(rows))
	for i, r := range rows {
		out[i] = appevents.SubjectRecord(r)
	}
	return out, nil
}

func (s *EventStore) StartScan(ctx context.Context, appID, from, to string, limit int) (int, error) {
	// The row makes a scan one: whoever comes second waits for it, and finds
	// nothing left to start.
	res, err := s.db.Exec(ctx, `INSERT INTO erasure_scans (app_id, stage) VALUES (@app, @to) ON CONFLICT (app_id, stage) DO NOTHING`,
		cask.Args{"app": appID, "to": to})
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return 0, err
	}
	res, err = s.db.Exec(ctx, `
		UPDATE erasures SET stage = @to WHERE id IN (
			SELECT id FROM erasures WHERE app_id = @app AND stage = @from ORDER BY erased_at, id LIMIT @lim)`,
		cask.Args{"app": appID, "from": from, "to": to, "lim": limit})
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = s.deleteScan(ctx, appID, to)
	}
	return int(n), err
}

func (s *EventStore) LockScan(ctx context.Context, appID, stage string) (string, bool, error) {
	position, err := s.db.Get[string](ctx, `SELECT position FROM erasure_scans WHERE app_id = @app AND stage = @stage FOR UPDATE`,
		cask.Args{"app": appID, "stage": stage})
	if errors.Is(err, cask.ErrNotFound) {
		return "", false, nil
	}
	return position, err == nil, err
}

func (s *EventStore) MoveScan(ctx context.Context, appID, stage, position string) error {
	_, err := s.db.Exec(ctx, `UPDATE erasure_scans SET position = @pos WHERE app_id = @app AND stage = @stage`,
		cask.Args{"app": appID, "stage": stage, "pos": position})
	return err
}

func (s *EventStore) deleteScan(ctx context.Context, appID, stage string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM erasure_scans WHERE app_id = @app AND stage = @stage`, cask.Args{"app": appID, "stage": stage})
	return err
}

func (s *EventStore) EndScan(ctx context.Context, appID, stage, next string) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		query := `UPDATE erasures SET stage = @next WHERE app_id = @app AND stage = @stage`
		if next == "" {
			query = `DELETE FROM erasures WHERE app_id = @app AND stage = @stage AND @next = ''`
		}
		if _, err := s.db.Exec(ctx, query, cask.Args{"app": appID, "stage": stage, "next": next}); err != nil {
			return err
		}
		return s.deleteScan(ctx, appID, stage)
	})
}

func (s *EventStore) Erasures(ctx context.Context, appID, stage string) ([]domain.Erasure, []domain.ErasedVisitor, error) {
	rows, err := s.db.List[struct {
		ID          string    `db:"id"`
		SubjectID   string    `db:"subject_id"`
		Replacement string    `db:"replacement"`
		Secret      []byte    `db:"secret"`
		ErasedAt    time.Time `db:"erased_at"`
	}](ctx, `SELECT id, subject_id, replacement, secret, erased_at FROM erasures WHERE app_id = @app AND stage = @stage ORDER BY id`,
		cask.Args{"app": appID, "stage": stage})
	if err != nil {
		return nil, nil, err
	}
	erasures := make([]domain.Erasure, len(rows))
	for i, r := range rows {
		erasures[i] = domain.Erasure{ID: r.ID, AppID: appID, SubjectID: r.SubjectID, Replacement: r.Replacement, Secret: r.Secret, At: r.ErasedAt}
	}
	aliases, err := s.db.List[struct {
		ErasureID   string    `db:"erasure_id"`
		AnonymousID string    `db:"anonymous_id"`
		Replacement string    `db:"replacement"`
		Since       time.Time `db:"since"`
		LinkedAt    time.Time `db:"linked_at"`
		Until       time.Time `db:"until"`
	}](ctx, `
		SELECT v.erasure_id, v.anonymous_id, v.replacement, v.since, v.linked_at, v.until
		FROM erasure_visitors v JOIN erasures x ON x.id = v.erasure_id
		WHERE x.app_id = @app AND x.stage = @stage`,
		cask.Args{"app": appID, "stage": stage})
	if err != nil {
		return nil, nil, err
	}
	visitors := make([]domain.ErasedVisitor, len(aliases))
	for i, r := range aliases {
		visitors[i] = domain.ErasedVisitor{
			ErasureID: r.ErasureID, AppID: appID, AnonymousID: r.AnonymousID, Replacement: r.Replacement,
			Since: r.Since, LinkedAt: r.LinkedAt, Until: r.Until,
		}
	}
	return erasures, visitors, nil
}

func (s *EventStore) PurgeErased(ctx context.Context, appID string, users, visitors []string) error {
	quoted := func(s string) (string, error) {
		b, err := json.Marshal(s)
		return string(b), err
	}
	app, err := quoted(appID)
	if err != nil {
		return err
	}
	// Whole strings of JSON: a part of one could be another's.
	names := make([]string, 0, len(users)+len(visitors))
	records := make([]string, 0, 2*len(users)+len(visitors))
	for _, id := range users {
		name, err := quoted(id)
		if err != nil {
			return err
		}
		names = append(names, name)
		records = append(records, name, domain.ClientIDPrefix(id, ""))
	}
	for _, id := range visitors {
		name, err := quoted(id)
		if err != nil {
			return err
		}
		// Where it says who sent the event; it may be any word elsewhere.
		names = append(names, `"anonymousId":`+name)
		records = append(records, domain.ClientIDPrefix("", id))
	}
	namesJSON, err := json.Marshal(names)
	if err != nil {
		return err
	}
	recordsJSON, err := json.Marshal(records)
	if err != nil {
		return err
	}
	// An envelope is not read as JSON: its key has a NUL, which PostgreSQL
	// takes in no text. A quote within a string has a backslash before it, so
	// nothing else looks like the payload.
	const mentioned = `EXISTS (SELECT 1 FROM json_array_elements_text(@names::json) AS n WHERE position(n IN `
	args := cask.Args{"app": app, "names": string(namesJSON)}
	if _, err := s.db.Exec(ctx, `
			DELETE FROM `+OutboxTable+` WHERE seq IN (
				SELECT m.seq FROM (
					SELECT seq, convert_from(decode(substring(convert_from(envelope, 'UTF8') FROM '"Payload":"([A-Za-z0-9+/=]*)"'), 'base64'), 'UTF8') AS body FROM `+OutboxTable+`
				) m
				WHERE position('"type":"event.ingested"' IN m.body) > 0 AND position('"appId":' || @app IN m.body) > 0
				  AND `+mentioned+`m.body) > 0))`, args); err != nil {
		return err
	}
	if _, err := s.db.Exec(ctx, `
			DELETE FROM `+WebhookTable+`
			WHERE event_type = 'event.ingested' AND '"' || tenant || '"' = @app
			  AND `+mentioned+`convert_from(payload, 'UTF8')) > 0)`, args); err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
			DELETE FROM ingest_errors
			WHERE '"' || app_id || '"' = @app
			  AND `+mentioned+`event_id || ' ' || reason || ' ' || payload_json::text) > 0)`,
		cask.Args{"app": app, "names": string(recordsJSON)})
	return err
}

const eventColumns = `event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json::text, occurred_at, received_at`

func (s *EventStore) LockEvents(ctx context.Context, appID string, eventIDs []string) (map[string]domain.Event, error) {
	ids, err := json.Marshal(eventIDs)
	if err != nil {
		return nil, err
	}
	// In order of their IDs, as EraseEvents, so that neither waits for a row
	// of the other while it holds one.
	rows, err := s.db.List[eventRow](ctx, `
		SELECT `+eventColumns+` FROM events
		WHERE app_id = @app AND event_id = ANY (ARRAY(SELECT json_array_elements_text(@ids::json)))
		ORDER BY event_id FOR UPDATE`,
		cask.Args{"app": appID, "ids": string(ids)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.Event, len(rows))
	for _, r := range rows {
		if out[r.EventID], err = r.toDomain(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *EventStore) EraseEvents(ctx context.Context, appID, after string, limit int, x *domain.Eraser) (string, error) {
	rows, err := s.db.List[eventRow](ctx, `
		SELECT `+eventColumns+` FROM events WHERE app_id = @app AND event_id > @after
		ORDER BY event_id LIMIT @lim`,
		cask.Args{"app": appID, "after": after, "lim": limit})
	if err != nil || len(rows) == 0 {
		return "", err
	}
	type change struct {
		Was string `json:"was"`
		newEvent
	}
	var changes []change
	for _, r := range rows {
		// Most events need not be decoded: nothing in them is about the users.
		properties := r.PropertiesJSON
		r.PropertiesJSON = ""
		ev, err := r.toDomain()
		if err != nil {
			return "", err
		}
		if _, theirs := x.Erase(ev); !theirs && !x.Mentions([]byte(properties)) {
			continue
		}
		// Numbers stay as they were written.
		dec := json.NewDecoder(strings.NewReader(properties))
		dec.UseNumber()
		if err := dec.Decode(&ev.Properties); err != nil {
			return "", err
		}
		erased, changed := x.Erase(ev)
		if !changed {
			continue
		}
		if erased.Properties == nil {
			erased.Properties = map[string]any{}
		}
		changes = append(changes, change{r.EventID, newEvent(erased)})
	}
	last := rows[len(rows)-1].EventID
	if len(changes) == 0 {
		return last, nil
	}
	b, err := json.Marshal(changes)
	if err != nil {
		return "", err
	}
	if _, err := s.db.Exec(ctx, `
		SELECT 1 FROM events WHERE app_id = @app AND event_id = ANY (ARRAY(SELECT was FROM json_to_recordset(@rows::json) AS r (was text)))
		ORDER BY event_id FOR UPDATE`, cask.Args{"app": appID, "rows": string(b)}); err != nil {
		return "", err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE events e SET event_id = r.event_id, subject_id = r.subject_id, anonymous_id = r.anonymous_id, org_id = r.org_id,
			source = r.source, properties_json = r.properties_json
		FROM json_to_recordset(@rows::json) AS r (was text, event_id text, subject_id text, anonymous_id text, org_id text, source text, properties_json jsonb)
		WHERE e.app_id = @app AND e.event_id = r.was`,
		cask.Args{"app": appID, "rows": string(b)})
	return last, err
}

func (s *EventStore) ArchiveErased(ctx context.Context, appID string) (time.Time, error) {
	return s.progress(ctx, archiveErased+appID)
}

func (s *EventStore) NoteArchiveErased(ctx context.Context, appID string, at time.Time) error {
	return s.setProgress(ctx, archiveErased+appID, at)
}

const archiveErased = "erase.archive:"
