package persistence

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/mast/event"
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
// one, and for an anonymous ID in or before which hour, and learns no more
// than that.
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

func (s *EventStore) ErasedIdentities(ctx context.Context, appID string, users, anonymousIDs []string) (erasedUsers map[string]bool, erasedVisitors map[string]time.Time, err error) {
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
		Digest string              `db:"digest"`
		Until  sql.Null[time.Time] `db:"until"`
	}](ctx, `
		SELECT digest, until FROM erased_identities
		WHERE app_id = @app AND digest = ANY (ARRAY(SELECT json_array_elements_text(@digests::json)))`,
		cask.Args{"app": appID, "digests": string(list)})
	if err != nil {
		return nil, nil, err
	}
	erasedUsers, erasedVisitors = map[string]bool{}, map[string]time.Time{}
	for _, r := range rows {
		if i := of[r.Digest]; i.kind == userDigest {
			erasedUsers[i.id] = true
		} else {
			erasedVisitors[i.id] = r.Until.V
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

	// The user's ID may have been reported as an anonymous one, too. That was
	// never linked: it counts as a visitor's.
	visitors := []domain.ErasedVisitor{{AnonymousID: e.SubjectID, Replacement: domain.NewReplacement()}}
	gone := make([]string, 0, len(aliases))
	for _, a := range aliases {
		gone = append(gone, a.AnonymousID)
		if a.AnonymousID == e.SubjectID {
			visitors[0].LinkedAt = a.CreatedAt
			continue
		}
		visitors = append(visitors, domain.ErasedVisitor{AnonymousID: a.AnonymousID, Replacement: domain.NewReplacement(), LinkedAt: a.CreatedAt})
	}
	if err := s.noteErased(ctx, e.AppID, []string{e.SubjectID}, gone, e.At); err != nil {
		return false, err
	}
	for i := range visitors {
		visitors[i].ErasureID, visitors[i].Until = e.ID, e.At
	}
	return true, s.addVisitors(ctx, e.AppID, visitors)
}

// noteErased keeps users and anonymousIDs as deleted, the latter up to the
// hour of at.
func (s *EventStore) noteErased(ctx context.Context, appID string, users, anonymousIDs []string, at time.Time) error {
	type tombstone struct {
		Digest string     `json:"digest"`
		Until  *time.Time `json:"until"`
	}
	var gone []tombstone
	for _, id := range users {
		d, err := s.digest(ctx, userDigest, id)
		if err != nil {
			return err
		}
		gone = append(gone, tombstone{Digest: d})
	}
	for _, id := range anonymousIDs {
		d, err := s.digest(ctx, visitorDigest, id)
		if err != nil {
			return err
		}
		gone = append(gone, tombstone{d, new(domain.ErasedUntil(at))})
	}
	rows, err := json.Marshal(gone)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO erased_identities (app_id, digest, until)
		SELECT @app, digest, until FROM json_to_recordset(@rows::json) AS r (digest text, until timestamptz)
		ORDER BY digest
		ON CONFLICT (app_id, digest) DO UPDATE SET until = EXCLUDED.until, mixed = false
		WHERE erased_identities.until < EXCLUDED.until`,
		cask.Args{"app": appID, "rows": string(rows)})
	return err
}

// addVisitors has visitors erased with the users they are of.
func (s *EventStore) addVisitors(ctx context.Context, appID string, visitors []domain.ErasedVisitor) error {
	type row struct {
		ErasureID   string    `json:"erasure_id"`
		AnonymousID string    `json:"anonymous_id"`
		Replacement string    `json:"replacement"`
		LinkedAt    time.Time `json:"linked_at"`
		Until       time.Time `json:"until"`
	}
	list := make([]row, len(visitors))
	for i, v := range visitors {
		list[i] = row{v.ErasureID, v.AnonymousID, v.Replacement, v.LinkedAt, v.Until}
	}
	rows, err := json.Marshal(list)
	if err != nil {
		return err
	}
	// What came before an earlier deletion of the same anonymous ID is that
	// one's still.
	_, err = s.db.Exec(ctx, `
		INSERT INTO erasure_visitors (erasure_id, app_id, anonymous_id, subject, replacement, since, linked_at, until)
		SELECT x.id, @app, r.anonymous_id, x.replacement, r.replacement,
			COALESCE((SELECT max(v.until) FROM erasure_visitors v WHERE v.app_id = @app AND v.anonymous_id = r.anonymous_id), '0001-01-01T00:00:00Z'),
			r.linked_at, r.until
		FROM json_to_recordset(@rows::json) AS r (erasure_id text, anonymous_id text, replacement text, linked_at timestamptz, until timestamptz)
		JOIN erasures x ON x.id = r.erasure_id
		ON CONFLICT (app_id, anonymous_id, until) DO NOTHING`,
		cask.Args{"app": appID, "rows": string(rows)})
	return err
}

func (s *EventStore) AddOwnVisitors(ctx context.Context, appID, stage string) error {
	// Each part goes through the app's events once at most.
	rows, err := s.db.List[struct {
		ErasureID   string    `db:"id"`
		ErasedAt    time.Time `db:"erased_at"`
		AnonymousID string    `db:"anonymous_id"`
	}](ctx, `
		WITH own AS MATERIALIZED (
			SELECT DISTINCT x.id, x.subject_id, x.erased_at, e.anonymous_id
			FROM events e JOIN erasures x ON x.app_id = e.app_id AND x.subject_id = e.subject_id
			WHERE e.app_id = @app AND x.stage = @stage AND e.anonymous_id <> '' AND e.received_at <= x.erased_at
			  AND NOT EXISTS (SELECT 1 FROM identity_aliases a WHERE a.app_id = e.app_id AND a.anonymous_id = e.anonymous_id)
			  AND NOT EXISTS (SELECT 1 FROM erasure_visitors v WHERE v.app_id = e.app_id AND v.anonymous_id = e.anonymous_id)
		), shared AS MATERIALIZED (
			SELECT o.anonymous_id FROM own o JOIN events e ON e.anonymous_id = o.anonymous_id
			WHERE e.app_id = @app AND e.subject_id NOT IN ('', o.subject_id) AND e.received_at <= o.erased_at
			UNION
			SELECT o.anonymous_id FROM own o JOIN events e ON e.subject_id = o.anonymous_id WHERE e.app_id = @app
		)
		SELECT id, erased_at, anonymous_id FROM own WHERE anonymous_id NOT IN (SELECT anonymous_id FROM shared)`,
		cask.Args{"app": appID, "stage": stage})
	if err != nil || len(rows) == 0 {
		return err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.AnonymousID
	}
	// One that a deleted user had before is of more than one person.
	_, before, err := s.ErasedIdentities(ctx, appID, nil, ids)
	if err != nil {
		return err
	}
	var visitors []domain.ErasedVisitor
	for _, r := range rows {
		if _, ok := before[r.AnonymousID]; ok {
			continue
		}
		if err := s.noteErased(ctx, appID, nil, []string{r.AnonymousID}, r.ErasedAt); err != nil {
			return err
		}
		visitors = append(visitors, domain.ErasedVisitor{ErasureID: r.ErasureID, AnonymousID: r.AnonymousID, Replacement: domain.NewReplacement(), Until: r.ErasedAt})
	}
	return s.addVisitors(ctx, appID, visitors)
}

func (s *EventStore) MixErased(ctx context.Context, late time.Time) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM erased_identities WHERE until < @late`, cask.Args{"late": late}); err != nil {
		return err
	}
	// All of them, for those of one day alone would stand out. The sort has
	// every row deleted before the first is inserted.
	_, err := s.db.Exec(ctx, `
		WITH gone AS (
			DELETE FROM erased_identities WHERE EXISTS (SELECT 1 FROM erased_identities WHERE NOT mixed)
			RETURNING app_id, digest, until
		)
		INSERT INTO erased_identities (app_id, digest, until, mixed)
		SELECT app_id, digest, until, true FROM gone ORDER BY digest COLLATE "C", app_id`)
	return err
}

func (s *EventStore) ErasedMixed(ctx context.Context) (time.Time, error) {
	return s.progress(ctx, mixErased)
}

func (s *EventStore) NoteErasedMixed(ctx context.Context, at time.Time) error {
	return s.setProgress(ctx, mixErased, at)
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

func (s *EventStore) LockScan(ctx context.Context, appID, stage string) (appevents.Scan, bool, error) {
	scan, err := s.db.Get[struct {
		Position string `db:"position"`
		Failed   int    `db:"failed"`
	}](ctx, `SELECT position, failed FROM erasure_scans WHERE app_id = @app AND stage = @stage FOR UPDATE`,
		cask.Args{"app": appID, "stage": stage})
	if errors.Is(err, cask.ErrNotFound) {
		return appevents.Scan{}, false, nil
	}
	return appevents.Scan(scan), err == nil, err
}

func (s *EventStore) MoveScan(ctx context.Context, appID, stage string, to appevents.Scan) error {
	_, err := s.db.Exec(ctx, `UPDATE erasure_scans SET position = @pos, failed = @failed WHERE app_id = @app AND stage = @stage`,
		cask.Args{"app": appID, "stage": stage, "pos": to.Position, "failed": to.Failed})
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

// purgePage is how many waiting messages are searched in one query.
const purgePage = 20000

func (s *EventStore) PurgeErased(ctx context.Context, appID string, erasures []domain.Erasure, visitors []domain.ErasedVisitor) error {
	x := domain.NewEraser(erasures, visitors)
	// What a message must have to be of any of them, or to mention one: the
	// ID as it is within a string of JSON.
	needles := make([]string, 0, len(erasures)+len(visitors))
	for _, e := range erasures {
		b, err := json.Marshal(e.SubjectID)
		if err != nil {
			return err
		}
		needles = append(needles, string(b[1:len(b)-1]))
	}
	for _, v := range visitors {
		b, err := json.Marshal(v.AnonymousID)
		if err != nil {
			return err
		}
		needles = append(needles, `"anonymousId":`+string(b))
	}
	app, err := json.Marshal(appID)
	if err != nil {
		return err
	}
	names, err := json.Marshal(needles)
	if err != nil {
		return err
	}
	// An envelope is not read as JSON: its key has a NUL, which PostgreSQL
	// takes in no text. A quote within a string has a backslash before it, so
	// nothing else looks like the payload.
	for _, q := range []struct{ table, column, body, where string }{
		{OutboxTable, "envelope", `convert_from(decode(substring(convert_from(envelope, 'UTF8') FROM '"Payload":"([A-Za-z0-9+/=]*)"'), 'base64'), 'UTF8')`, `true`},
		{WebhookTable, "payload", `convert_from(payload, 'UTF8')`, `event_type = 'event.ingested' AND tenant = @app`},
	} {
		for after := int64(0); ; {
			// Each message is decoded once, however many IDs are looked for.
			rows, err := s.db.List[struct {
				Seq  int64  `db:"seq"`
				Last int64  `db:"last"`
				Raw  []byte `db:"raw"`
				Body string `db:"body"`
			}](ctx, `
				WITH page AS MATERIALIZED (
					SELECT seq, `+q.column+` AS raw, `+q.body+` AS body FROM `+q.table+`
					WHERE seq > @after AND `+q.where+` ORDER BY seq LIMIT @lim
				)
				SELECT 0 AS seq, max(seq) AS last, ''::bytea AS raw, '' AS body FROM page HAVING count(*) > 0
				UNION ALL
				SELECT seq, 0, raw, body FROM page
				WHERE position('"type":"event.ingested"' IN body) > 0 AND position('"appId":' || @quoted IN body) > 0
				  AND EXISTS (SELECT 1 FROM json_array_elements_text(@names::json) AS n WHERE position(n IN body) > 0)`,
				cask.Args{"app": appID, "quoted": string(app), "after": after, "lim": purgePage, "names": string(names)})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			messages := make([]waiting, 0, len(rows))
			for _, r := range rows {
				if r.Last > 0 {
					after = r.Last
					continue
				}
				messages = append(messages, waiting{seq: r.Seq, raw: r.Raw, body: r.Body})
			}
			if err := s.purge(ctx, appID, q.table, q.column, messages, x); err != nil {
				return err
			}
		}
	}
	return s.purgeRejected(ctx, appID, erasures, visitors)
}

// waiting is a message on its way out: the row it is in, and its body.
type waiting struct {
	seq  int64
	raw  []byte
	body string
}

// purge deletes from messages those about the users of x, and takes the users
// out of another's that mention them.
func (s *EventStore) purge(ctx context.Context, appID, table, column string, messages []waiting, x *domain.Eraser) error {
	type found struct {
		waiting
		message event.Message[event.EventIngestedData]
	}
	var list []found
	var ids []string
	for _, w := range messages {
		m := found{waiting: w}
		dec := json.NewDecoder(strings.NewReader(w.body))
		dec.UseNumber() // a number stays as it was written
		if err := dec.Decode(&m.message); err != nil {
			return err
		}
		if m.message.Data.AppID != appID {
			continue
		}
		list = append(list, m)
		ids = append(ids, m.message.Data.EventID)
	}
	if len(list) == 0 {
		return nil
	}
	received, err := s.receivedAt(ctx, appID, ids)
	if err != nil {
		return err
	}
	type change struct {
		Seq int64  `json:"seq"`
		Raw []byte `json:"raw"`
	}
	var gone []int64
	var changes []change
	for _, m := range list {
		d := &m.message.Data
		ev := domain.Event{
			EventID: d.EventID, AppID: d.AppID, Env: d.Env, Name: d.Name, SubjectID: d.SubjectID, AnonymousID: d.AnonymousID,
			OrgID: d.OrgID, Source: d.Source, Value: d.Value, Properties: d.Properties, OccurredAt: d.OccurredAt, ReceivedAt: d.OccurredAt,
		}
		if at, ok := received[d.EventID]; ok {
			ev.ReceivedAt = at
		}
		if x.Theirs(ev) {
			gone = append(gone, m.seq)
			continue
		}
		ev, changed := x.Erase(ev)
		if !changed {
			continue
		}
		d.EventID, d.OrgID, d.Source, d.Properties = ev.EventID, ev.OrgID, ev.Source, ev.Properties
		raw, err := json.Marshal(m.message)
		if err != nil {
			return err
		}
		if table == OutboxTable {
			var envelope map[string]json.RawMessage
			if err := json.Unmarshal(m.raw, &envelope); err != nil {
				return err
			}
			if envelope["Payload"], err = json.Marshal(raw); err != nil {
				return err
			}
			if raw, err = json.Marshal(envelope); err != nil {
				return err
			}
		}
		changes = append(changes, change{m.seq, raw})
	}
	if len(gone) > 0 {
		b, err := json.Marshal(gone)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, `DELETE FROM `+table+` WHERE seq = ANY (ARRAY(SELECT json_array_elements_text(@seqs::json)::bigint))`,
			cask.Args{"seqs": string(b)}); err != nil {
			return err
		}
	}
	if len(changes) == 0 {
		return nil
	}
	b, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE `+table+` t SET `+column+` = decode(r.raw, 'base64')
		FROM json_to_recordset(@rows::json) AS r (seq bigint, raw text) WHERE t.seq = r.seq`, cask.Args{"rows": string(b)})
	return err
}

// receivedAt returns when those of the events that are still stored came.
func (s *EventStore) receivedAt(ctx context.Context, appID string, eventIDs []string) (map[string]time.Time, error) {
	ids, err := json.Marshal(eventIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.List[struct {
		ID         string    `db:"event_id"`
		ReceivedAt time.Time `db:"received_at"`
	}](ctx, `
		SELECT event_id, received_at FROM events
		WHERE app_id = @app AND event_id = ANY (ARRAY(SELECT json_array_elements_text(@ids::json)))`,
		cask.Args{"app": appID, "ids": string(ids)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.ID] = r.ReceivedAt
	}
	return out, nil
}

// purgeRejected deletes the records of events that were not taken: those that
// name a user anywhere, and those that came under an anonymous ID while that
// was theirs.
func (s *EventStore) purgeRejected(ctx context.Context, appID string, erasures []domain.Erasure, visitors []domain.ErasedVisitor) error {
	type record struct {
		Text  string     `json:"text"`
		Since *time.Time `json:"since"`
		Until *time.Time `json:"until"`
	}
	records := make([]record, 0, 2*len(erasures)+len(visitors))
	for _, e := range erasures {
		// Whole strings of JSON: a part of one could be another's.
		quoted, err := json.Marshal(e.SubjectID)
		if err != nil {
			return err
		}
		records = append(records, record{Text: string(quoted)}, record{Text: domain.ClientIDPrefix(e.SubjectID, "")})
	}
	for _, v := range visitors {
		records = append(records, record{domain.ClientIDPrefix("", v.AnonymousID), &v.Since, &v.Until})
	}
	b, err := json.Marshal(records)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		WITH kept AS MATERIALIZED (
			SELECT id, occurred_at, event_id || ' ' || reason || ' ' || payload_json::text AS body FROM ingest_errors WHERE app_id = @app
		)
		DELETE FROM ingest_errors WHERE id IN (
			SELECT kept.id FROM kept WHERE EXISTS (
				SELECT 1 FROM json_to_recordset(@records::json) AS r (text text, since timestamptz, until timestamptz)
				WHERE position(r.text IN kept.body) > 0 AND (r.until IS NULL OR kept.occurred_at > r.since AND kept.occurred_at <= r.until)))`,
		cask.Args{"app": appID, "records": string(b)})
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

func (s *EventStore) MeasuredComings(ctx context.Context, appID string) ([]domain.Measured, error) {
	rows, err := s.db.List[struct {
		Env  string    `db:"env"`
		Name string    `db:"name"`
		From time.Time `db:"started_at"`
	}](ctx, `
		SELECT x.env, n.name, x.started_at FROM experiments x, (VALUES (@came::text), (@went::text)) AS n (name)
		WHERE x.app_id = @app AND x.state IN ('running', 'paused') AND x.started_at IS NOT NULL
		  AND (x.primary_json->>'eventName' = n.name OR x.guardrails_json @> jsonb_build_array(jsonb_build_object('eventName', n.name)))`,
		cask.Args{"app": appID, "came": domain.UserCreated, "went": domain.UserDeleted})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Measured, len(rows))
	for i, r := range rows {
		out[i] = domain.Measured(r)
	}
	return out, nil
}

func (s *EventStore) MixComings(ctx context.Context, appID string) error {
	const columns = `event_id, app_id, env, name, subject_id, anonymous_id, org_id, source, value, properties_json, occurred_at, received_at`
	// Their IDs are random. The sort has every row deleted before the first is
	// inserted.
	_, err := s.db.Exec(ctx, `
		WITH gone AS (
			DELETE FROM events WHERE app_id = @app AND name IN (@came, @went) AND subject_id LIKE @erased
			RETURNING `+columns+`
		)
		INSERT INTO events (`+columns+`) SELECT `+columns+` FROM gone ORDER BY event_id COLLATE "C"`,
		cask.Args{"app": appID, "came": domain.UserCreated, "went": domain.UserDeleted, "erased": domain.ErasedPrefix + "%"})
	return err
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

const (
	archiveErased = "erase.archive:"
	mixErased     = "erase.mix"
)
