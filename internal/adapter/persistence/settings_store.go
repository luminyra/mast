package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/mast/internal/application/settings"
)

// SettingsStore implements application/settings.Store on PostgreSQL.
type SettingsStore struct{ db *cask.DB }

var _ settings.Store = (*SettingsStore)(nil)

// NewSettingsStore returns a SettingsStore backed by db.
func NewSettingsStore(db *cask.DB) *SettingsStore { return &SettingsStore{db: db} }

// Tx runs fn in a transaction.
func (s *SettingsStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	return s.db.Tx(ctx, fn)
}

// Touch counts up the revision of all settings, whose row stays locked until
// the transaction of ctx ends.
func (s *SettingsStore) Touch(ctx context.Context) (int64, error) {
	return s.db.Get[int64](ctx, `UPDATE settings_revision SET revision = revision + 1 RETURNING revision`)
}

// SettingsRevision returns the revision of all settings.
func (s *SettingsStore) SettingsRevision(ctx context.Context) (int64, error) {
	return s.db.Get[int64](ctx, `SELECT revision FROM settings_revision`)
}

// Everything returns all settings, as of one moment.
func (s *SettingsStore) Everything(ctx context.Context) (settings.Everything, error) {
	var out settings.Everything
	err := s.db.TxWith(ctx, sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}, func(ctx context.Context) error {
		var err error
		if out.Apps, err = s.Apps(ctx); err != nil {
			return err
		}
		if out.Keys, err = s.keys(ctx, "", nil); err != nil {
			return err
		}
		out.Webhooks, err = s.webhooks(ctx, "", nil)
		return err
	})
	return out, err
}

type appRow struct {
	ID          string    `db:"app_id"`
	Enabled     bool      `db:"enabled"`
	EventsOnly  bool      `db:"events_only"`
	WardKey     string    `db:"ward_key"`
	WardKeyHint string    `db:"ward_key_hint"`
	Revision    int64     `db:"revision"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

const appColumns = "app_id, enabled, events_only, ward_key, ward_key_hint, revision, created_at, updated_at"

func (r appRow) toDomain() settings.App {
	return settings.App{
		ID: r.ID, Enabled: r.Enabled, EventsOnly: r.EventsOnly, WardKey: r.WardKey, WardKeyHint: r.WardKeyHint, Revision: r.Revision,
		CreateTime: r.CreatedAt.UTC(), UpdateTime: r.UpdatedAt.UTC(),
	}
}

func appArgs(a settings.App) cask.Args {
	return cask.Args{
		"app": a.ID, "enabled": a.Enabled, "events": a.EventsOnly, "key": a.WardKey, "hint": a.WardKeyHint, "revision": a.Revision, "created": a.CreateTime, "updated": a.UpdateTime,
	}
}

// Apps lists the apps by ID.
func (s *SettingsStore) Apps(ctx context.Context) ([]settings.App, error) {
	rows, err := s.db.List[appRow](ctx, `SELECT `+appColumns+` FROM apps ORDER BY app_id`)
	if err != nil {
		return nil, err
	}
	out := make([]settings.App, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// App returns an app, false without it.
func (s *SettingsStore) App(ctx context.Context, id string) (settings.App, bool, error) {
	r, err := s.db.Get[appRow](ctx, `SELECT `+appColumns+` FROM apps WHERE app_id = @app`, cask.Args{"app": id})
	if errors.Is(err, cask.ErrNotFound) {
		return settings.App{}, false, nil
	}
	return r.toDomain(), err == nil, err
}

// AddApp stores a new app.
func (s *SettingsStore) AddApp(ctx context.Context, a settings.App) error {
	_, err := s.db.Exec(ctx, `INSERT INTO apps (`+appColumns+`) VALUES (@app, @enabled, @events, @key, @hint, @revision, @created, @updated)`, appArgs(a))
	return err
}

// SaveApp updates an app.
func (s *SettingsStore) SaveApp(ctx context.Context, a settings.App) error {
	_, err := s.db.Exec(ctx, `
		UPDATE apps SET enabled = @enabled, events_only = @events, ward_key = @key, ward_key_hint = @hint, revision = @revision, updated_at = @updated
		WHERE app_id = @app`, appArgs(a))
	return err
}

// DeleteApp deletes an app with its keys and its webhook.
func (s *SettingsStore) DeleteApp(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM apps WHERE app_id = @app`, cask.Args{"app": id})
	return err
}

// AppUsed reports whether anything of the app is stored. Archived events have
// left their rollups behind.
func (s *SettingsStore) AppUsed(ctx context.Context, id string) (bool, error) {
	return s.db.Get[bool](ctx, `
		SELECT EXISTS (SELECT 1 FROM flag_releases WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM flag_drafts WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM flag_instances WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM event_schemas WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM events WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM ingest_errors WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM identity_aliases WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM metric_rollups WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM experiments WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM erasures WHERE app_id = @app)
			OR EXISTS (SELECT 1 FROM erased_identities WHERE app_id = @app)`, cask.Args{"app": id})
}

type keyRow struct {
	ID        string    `db:"id"`
	App       string    `db:"app_id"`
	Name      string    `db:"name"`
	Kind      string    `db:"kind"`
	Env       string    `db:"env"`
	Digest    string    `db:"digest"`
	Hint      string    `db:"hint"`
	CreatedAt time.Time `db:"created_at"`
	CreatedBy string    `db:"created_by"`
}

const keyColumns = "id, app_id, name, kind, env, digest, hint, created_at, created_by"

func (r keyRow) toDomain() settings.Key {
	return settings.Key{
		ID: r.ID, App: r.App, Name: r.Name, Kind: settings.Kind(r.Kind), Env: r.Env, Digest: r.Digest, Hint: r.Hint,
		CreateTime: r.CreatedAt.UTC(), CreatedBy: r.CreatedBy,
	}
}

func (s *SettingsStore) keys(ctx context.Context, where string, args cask.Args) ([]settings.Key, error) {
	rows, err := s.db.List[keyRow](ctx, `SELECT `+keyColumns+` FROM app_keys `+where+` ORDER BY created_at, id`, args)
	if err != nil {
		return nil, err
	}
	out := make([]settings.Key, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// Keys lists the keys of an app, the oldest first.
func (s *SettingsStore) Keys(ctx context.Context, app string) ([]settings.Key, error) {
	return s.keys(ctx, `WHERE app_id = @app`, cask.Args{"app": app})
}

// AddKey stores a key, unless there is one with its digest.
func (s *SettingsStore) AddKey(ctx context.Context, k settings.Key) (bool, error) {
	res, err := s.db.Exec(ctx, `
		INSERT INTO app_keys (`+keyColumns+`) VALUES (@id, @app, @name, @kind, @env, @digest, @hint, @created, @by)
		ON CONFLICT (digest) DO NOTHING`, cask.Args{
		"id": k.ID, "app": k.App, "name": k.Name, "kind": string(k.Kind), "env": k.Env, "digest": k.Digest, "hint": k.Hint,
		"created": k.CreateTime, "by": k.CreatedBy,
	})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteKey deletes a key and returns it, false without it.
func (s *SettingsStore) DeleteKey(ctx context.Context, app, id string) (settings.Key, bool, error) {
	r, err := s.db.Get[keyRow](ctx, `DELETE FROM app_keys WHERE app_id = @app AND id = @id RETURNING `+keyColumns, cask.Args{"app": app, "id": id})
	if errors.Is(err, cask.ErrNotFound) {
		return settings.Key{}, false, nil
	}
	return r.toDomain(), err == nil, err
}

type webhookRow struct {
	App       string    `db:"app_id"`
	Enabled   bool      `db:"enabled"`
	Settings  []byte    `db:"settings"`
	Secrets   string    `db:"secrets"`
	Hints     []byte    `db:"hints"`
	Revision  int64     `db:"revision"`
	UpdatedAt time.Time `db:"updated_at"`
}

const webhookColumns = "app_id, enabled, settings, secrets, hints, revision, updated_at"

// toDomain returns the webhook of a row, with a Problem when it cannot be
// read, which is no error: the other apps go on.
func (r webhookRow) toDomain() settings.Webhook {
	w := settings.Webhook{App: r.App, Enabled: r.Enabled, Revision: r.Revision, Sealed: r.Secrets, UpdateTime: r.UpdatedAt.UTC()}
	if err := errors.Join(json.Unmarshal(r.Settings, &w.Plain), json.Unmarshal(r.Hints, &w.Hints)); err != nil {
		w.Problem = fmt.Errorf("%w: %w", settings.ErrUnreadable, err)
	}
	return w
}

func (s *SettingsStore) webhooks(ctx context.Context, where string, args cask.Args) ([]settings.Webhook, error) {
	rows, err := s.db.List[webhookRow](ctx, `SELECT `+webhookColumns+` FROM app_webhooks `+where+` ORDER BY app_id`, args)
	if err != nil {
		return nil, err
	}
	out := make([]settings.Webhook, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// Webhook returns that of an app, false without it.
func (s *SettingsStore) Webhook(ctx context.Context, app string) (settings.Webhook, bool, error) {
	list, err := s.webhooks(ctx, `WHERE app_id = @app`, cask.Args{"app": app})
	if err != nil || len(list) == 0 {
		return settings.Webhook{}, false, err
	}
	return list[0], true, nil
}

// SaveWebhook adds the webhook of an app, or replaces the one there is.
func (s *SettingsStore) SaveWebhook(ctx context.Context, w settings.Webhook) error {
	plain, err := json.Marshal(w.Plain)
	if err != nil {
		return err
	}
	hints, err := json.Marshal(w.Hints)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO app_webhooks (`+webhookColumns+`) VALUES (@app, @enabled, @settings::jsonb, @secrets, @hints::jsonb, @revision, @updated)
		ON CONFLICT (app_id) DO UPDATE SET enabled = excluded.enabled, settings = excluded.settings, secrets = excluded.secrets,
			hints = excluded.hints, revision = excluded.revision, updated_at = excluded.updated_at`, cask.Args{
		"app": w.App, "enabled": w.Enabled, "settings": string(plain), "secrets": w.Sealed, "hints": string(hints), "revision": w.Revision, "updated": w.UpdateTime,
	})
	return err
}

// DeleteWebhook deletes the webhook of an app.
func (s *SettingsStore) DeleteWebhook(ctx context.Context, app string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM app_webhooks WHERE app_id = @app`, cask.Args{"app": app})
	return err
}

// Reseal seals every secret again that was not sealed with the current key, so
// that the keys before it can go. It returns how many it sealed again, and how
// many it could not open, which stay as they are.
func (s *SettingsStore) Reseal(ctx context.Context, keys stored.Resealer) (sealed, lost int, err error) {
	again := func(old stored.Values, binding, query, app string) error {
		text, stale, err := old.Reseal(keys, binding)
		switch {
		case err != nil:
			lost++     // which the caller reports; the others go on.
			return nil //nolint:nilerr // see above.
		case !stale:
			return nil
		}
		// Only over what was read: somebody may have saved another meanwhile.
		res, err := s.db.Exec(ctx, query, cask.Args{"app": app, "old": old.Sealed, "new": text})
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		sealed += int(n)
		return err
	}
	all, err := s.Everything(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, a := range all.Apps {
		if err := again(a.SealedWardKey(), settings.WardKeyBinding(a.ID), `UPDATE apps SET ward_key = @new WHERE app_id = @app AND ward_key = @old`, a.ID); err != nil {
			return sealed, lost, err
		}
	}
	for _, w := range all.Webhooks {
		if err := again(w.Values, w.Binding(), `UPDATE app_webhooks SET secrets = @new WHERE app_id = @app AND secrets = @old`, w.App); err != nil {
			return sealed, lost, err
		}
	}
	return sealed, lost, nil
}
