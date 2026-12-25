// Package persistence stores mast's flag releases, events, schemas, rollups,
// and experiments in PostgreSQL through cask.
package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/luminyra/cask"
	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// FlagStore implements application/flags.Store on PostgreSQL.
type FlagStore struct{ db *cask.DB }

var _ appflags.Store = (*FlagStore)(nil)

// NewFlagStore returns a FlagStore backed by db.
func NewFlagStore(db *cask.DB) *FlagStore { return &FlagStore{db: db} }

// Tx runs fn in a transaction, one at a time for each app and environment.
func (s *FlagStore) Tx(ctx context.Context, appID, env string, fn func(context.Context) error) error {
	return s.db.Tx(ctx, func(ctx context.Context) error {
		if _, err := s.db.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('mast.flags/' || @app || '/' || @env, 0))`,
			cask.Args{"app": appID, "env": env}); err != nil {
			return err
		}
		return fn(ctx)
	})
}

// storedDocument parses what the database has. That it cannot be read is no
// fault of who asks, which the error of ParseDocument would say.
func storedDocument(raw string) (vane.Document, string, error) {
	doc, canon, _, err := domain.ParseDocument(raw)
	if err != nil {
		err = fmt.Errorf("%w: %v", domain.ErrUnreadable, err) //nolint:errorlint // For the reason above.
	}
	return doc, canon, err
}

type draftRow struct {
	AppID        string    `db:"app_id"`
	Env          string    `db:"env"`
	DocumentJSON string    `db:"document_json"`
	BaseVersion  int64     `db:"base_version"`
	Revision     int64     `db:"revision"`
	UpdatedBy    string    `db:"updated_by"`
	UpdatedAt    time.Time `db:"updated_at"`
}

func (r draftRow) toDomain() (domain.Draft, error) {
	doc, canon, err := storedDocument(r.DocumentJSON)
	return domain.Draft{
		AppID:       r.AppID,
		Env:         r.Env,
		Document:    doc,
		RawJSON:     canon,
		BaseVersion: r.BaseVersion,
		Revision:    r.Revision,
		UpdatedBy:   r.UpdatedBy,
		UpdatedAt:   r.UpdatedAt.UTC(),
		Unreadable:  err != nil,
	}, err
}

type releaseRow struct {
	AppID        string    `db:"app_id"`
	Env          string    `db:"env"`
	Version      int64     `db:"version"`
	DocumentJSON string    `db:"document_json"`
	SHA256       string    `db:"sha256"`
	Comment      string    `db:"comment"`
	PublishedBy  string    `db:"published_by"`
	PublishedAt  time.Time `db:"published_at"`
}

func (r releaseRow) toDomain() (domain.Release, error) {
	doc, canon, err := storedDocument(r.DocumentJSON)
	return domain.Release{
		AppID:       r.AppID,
		Env:         r.Env,
		Version:     r.Version,
		Document:    doc,
		RawJSON:     canon,
		SHA256:      r.SHA256,
		Comment:     r.Comment,
		PublishedBy: r.PublishedBy,
		PublishedAt: r.PublishedAt.UTC(),
		Unreadable:  err != nil,
	}, err
}

type instanceRow struct {
	AppID           string    `db:"app_id"`
	Env             string    `db:"env"`
	InstanceID      string    `db:"instance_id"`
	Service         string    `db:"service"`
	AppliedVersion  int64     `db:"applied_version"`
	RejectedVersion int64     `db:"rejected_version"`
	RejectReason    string    `db:"reject_reason"`
	SDKVersion      string    `db:"sdk_version"`
	LastSeenAt      time.Time `db:"last_seen_at"`
	TakesKills      bool      `db:"takes_kills"`
}

func (s *FlagStore) GetDraft(ctx context.Context, appID, env string) (domain.Draft, bool, error) {
	row, err := s.db.Get[draftRow](ctx, `
		SELECT app_id, env, document_json::text, base_version, revision, updated_by, updated_at
		FROM flag_drafts WHERE app_id = @app AND env = @env`,
		cask.Args{"app": appID, "env": env})
	if errors.Is(err, cask.ErrNotFound) {
		return domain.Draft{}, false, nil
	}
	if err != nil {
		return domain.Draft{}, false, err
	}
	d, err := row.toDomain()
	return d, true, err
}

// SaveDraft stores d and returns its new revision.
func (s *FlagStore) SaveDraft(ctx context.Context, d domain.Draft) (int64, error) {
	return s.db.Get[int64](ctx, `
		INSERT INTO flag_drafts (app_id, env, document_json, base_version, revision, updated_by, updated_at)
		VALUES (@app, @env, @doc::jsonb, @base, nextval('flag_draft_revisions'), @by, @at)
		ON CONFLICT (app_id, env) DO UPDATE SET
			document_json = EXCLUDED.document_json,
			base_version = EXCLUDED.base_version,
			revision = EXCLUDED.revision,
			updated_by = EXCLUDED.updated_by,
			updated_at = EXCLUDED.updated_at
		RETURNING revision`,
		cask.Args{"app": d.AppID, "env": d.Env, "doc": d.RawJSON, "base": d.BaseVersion, "by": d.UpdatedBy, "at": d.UpdatedAt})
}

func (s *FlagStore) DeleteDraft(ctx context.Context, appID, env string) (bool, error) {
	res, err := s.db.Exec(ctx, `DELETE FROM flag_drafts WHERE app_id = @app AND env = @env`,
		cask.Args{"app": appID, "env": env})
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

type latestRow struct {
	Version int64  `db:"version"`
	Kills   string `db:"kills"`
}

// Latest returns the version of the latest release and the kills beside it.
func (s *FlagStore) Latest(ctx context.Context, appID, env string) (appflags.Latest, error) {
	row, err := s.db.Get[latestRow](ctx, `
		SELECT (SELECT coalesce(max(version), 0) FROM flag_releases WHERE app_id = @app AND env = @env) AS version,
			(SELECT coalesce(json_agg(flag_key)::text, '') FROM flag_kills WHERE app_id = @app AND env = @env) AS kills`,
		cask.Args{"app": appID, "env": env})
	out := appflags.Latest{Version: row.Version}
	if err == nil && row.Kills != "" {
		err = json.Unmarshal([]byte(row.Kills), &out.Kills)
		slices.Sort(out.Kills)
	}
	return out, err
}

// flagsOf is the flags of a release, none when they are not even an object.
const flagsOf = `CASE WHEN jsonb_typeof(document_json->'flags') = 'object' THEN document_json->'flags' ELSE '{}' END`

type releasedRow struct {
	Key    string `db:"key"`
	Killed bool   `db:"killed"`
}

func (s *FlagStore) ReleasedFlags(ctx context.Context, appID, env string, version int64) (map[string]bool, error) {
	rows, err := s.db.List[releasedRow](ctx, `
		SELECT f.key, coalesce(f.value->'killed' = 'true', false) AS killed
		FROM flag_releases, jsonb_each(`+flagsOf+`) f
		WHERE app_id = @app AND env = @env AND version = @ver`,
		cask.Args{"app": appID, "env": env, "ver": version})
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.Key] = r.Killed
	}
	return out, err
}

// AddKill keeps the first of two kills of a flag.
func (s *FlagStore) AddKill(ctx context.Context, k appflags.Kill) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO flag_kills (app_id, env, flag_key, comment, killed_by, killed_at) VALUES (@app, @env, @key, @comment, @by, @at)
		ON CONFLICT (app_id, env, flag_key) DO NOTHING`,
		cask.Args{"app": k.AppID, "env": k.Env, "key": k.Flag, "comment": k.Comment, "by": k.By, "at": k.At})
	return err
}

func (s *FlagStore) DeleteKills(ctx context.Context, appID, env string, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	_, err := s.db.Exec(ctx, `DELETE FROM flag_kills WHERE app_id = @app AND env = @env AND flag_key IN (@keys)`,
		cask.Args{"app": appID, "env": env, "keys": keys})
	return err
}

func (s *FlagStore) GetRelease(ctx context.Context, appID, env string, version int64) (domain.Release, bool, error) {
	row, err := s.db.Get[releaseRow](ctx, `
		SELECT app_id, env, version, document_json::text, sha256, comment, published_by, published_at
		FROM flag_releases WHERE app_id = @app AND env = @env AND version = @ver`,
		cask.Args{"app": appID, "env": env, "ver": version})
	if errors.Is(err, cask.ErrNotFound) {
		return domain.Release{}, false, nil
	}
	if err != nil {
		return domain.Release{}, false, err
	}
	rel, err := row.toDomain()
	return rel, true, err
}

func (s *FlagStore) ListReleases(ctx context.Context, appID, env string, before int64, limit int) ([]domain.Release, error) {
	rows, err := s.db.List[releaseRow](ctx, `
		SELECT app_id, env, version, document_json::text, sha256, comment, published_by, published_at
		FROM flag_releases WHERE app_id = @app AND env = @env AND version < @before
		ORDER BY version DESC LIMIT @lim`,
		cask.Args{"before": before, "app": appID, "env": env, "lim": limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Release, 0, len(rows))
	for _, r := range rows {
		rel, _ := r.toDomain() // Unreadable says as much.
		out = append(out, rel)
	}
	return out, nil
}

func (s *FlagStore) CreateRelease(ctx context.Context, r domain.Release) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO flag_releases (app_id, env, version, document_json, sha256, comment, published_by, published_at)
		VALUES (@app, @env, @ver, @doc::jsonb, @sha, @comment, @by, @at)`,
		cask.Args{
			"app": r.AppID, "env": r.Env, "ver": r.Version, "doc": r.RawJSON,
			"sha": r.SHA256, "comment": r.Comment, "by": r.PublishedBy, "at": r.PublishedAt,
		})
	return err
}

func (s *FlagStore) KilledWhenLastReleased(ctx context.Context, appID, env string, keys []string) ([]string, error) {
	return s.db.List[string](ctx, `
		SELECT key FROM (
			SELECT DISTINCT ON (f.key) f.key, f.value->'killed' AS killed
			FROM flag_releases, jsonb_each(`+flagsOf+`) f
			WHERE app_id = @app AND env = @env AND f.key IN (@keys)
			ORDER BY f.key, version DESC) last
		WHERE killed = 'true'`,
		cask.Args{"app": appID, "env": env, "keys": keys})
}

// UpsertInstance stores all that st says. A report that does not say that the
// backend takes kills so takes back what an earlier one said.
func (s *FlagStore) UpsertInstance(ctx context.Context, st domain.InstanceStatus) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO flag_instances (app_id, env, instance_id, service, applied_version, rejected_version, reject_reason, sdk_version, last_seen_at, takes_kills)
		VALUES (@app, @env, @id, @svc, @applied, @rejected, @reason, @sdk, @seen, @takes)
		ON CONFLICT (app_id, env, instance_id) DO UPDATE SET
			service = EXCLUDED.service,
			applied_version = EXCLUDED.applied_version,
			rejected_version = EXCLUDED.rejected_version,
			reject_reason = EXCLUDED.reject_reason,
			sdk_version = EXCLUDED.sdk_version,
			last_seen_at = EXCLUDED.last_seen_at,
			takes_kills = EXCLUDED.takes_kills`,
		cask.Args{
			"app": st.AppID, "env": st.Env, "id": st.InstanceID, "svc": st.Service,
			"applied": st.AppliedVersion, "rejected": st.RejectedVersion, "reason": st.RejectReason,
			"sdk": st.SDKVersion, "seen": st.LastSeenAt, "takes": st.TakesKills,
		})
	return err
}

func (s *FlagStore) DeleteInstances(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `DELETE FROM flag_instances WHERE last_seen_at < @before`, cask.Args{"before": before})
	return err
}

func (s *FlagStore) ListInstances(ctx context.Context, appID, env string, since time.Time) ([]domain.InstanceStatus, error) {
	rows, err := s.db.List[instanceRow](ctx, `
		SELECT app_id, env, instance_id, service, applied_version, rejected_version, reject_reason, sdk_version, last_seen_at, takes_kills
		FROM flag_instances WHERE app_id = @app AND env = @env AND last_seen_at >= @since
		ORDER BY last_seen_at DESC`,
		cask.Args{"since": since, "app": appID, "env": env})
	if err != nil {
		return nil, err
	}
	out := make([]domain.InstanceStatus, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.InstanceStatus{
			AppID:           r.AppID,
			Env:             r.Env,
			InstanceID:      r.InstanceID,
			Service:         r.Service,
			AppliedVersion:  r.AppliedVersion,
			RejectedVersion: r.RejectedVersion,
			RejectReason:    r.RejectReason,
			SDKVersion:      r.SDKVersion,
			LastSeenAt:      r.LastSeenAt.UTC(),
			TakesKills:      r.TakesKills,
		})
	}
	return out, nil
}

type envRow struct {
	Env string `db:"env"`
}

// ListEnvs returns the environments appID has releases, drafts, instances or
// experiments in, by name.
func (s *FlagStore) ListEnvs(ctx context.Context, appID string) ([]string, error) {
	rows, err := s.db.List[envRow](ctx, `
		SELECT env FROM flag_releases WHERE app_id = @app
		UNION SELECT env FROM flag_drafts WHERE app_id = @app
		UNION SELECT env FROM flag_instances WHERE app_id = @app
		UNION SELECT env FROM experiments WHERE app_id = @app
		ORDER BY env`,
		cask.Args{"app": appID})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Env)
	}
	return out, nil
}
