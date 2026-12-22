package flags

import (
	"context"
	"time"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/wake"
)

// Service orchestrates flag control-plane use cases.
type Service struct {
	store     Store
	audit     Audit
	publisher Publisher
	hub       *Hub
	now       NowFunc
}

// New constructs a flags Service.
func New(store Store, audit Audit, publisher Publisher, hub *Hub) *Service {
	if hub == nil {
		hub = NewHub()
	}
	return &Service{
		store:     store,
		audit:     audit,
		publisher: publisher,
		hub:       hub,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the clock for deterministic tests.
func (s *Service) SetClock(fn NowFunc) { s.now = fn }

// GetRelease returns version (or latest when version == 0). If no release has
// been published yet for (appID, env), version 0 with an empty document is returned.
func (s *Service) GetRelease(ctx context.Context, appID, env string, version int64) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	if version == 0 {
		rel, ok, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return domain.Release{}, err
		}
		if !ok {
			doc, raw, sha := domain.EmptyDocument()
			return domain.Release{AppID: appID, Env: env, Version: 0, Document: doc, RawJSON: raw, SHA256: sha}, nil
		}
		return rel, nil
	}
	rel, ok, err := s.store.GetRelease(ctx, appID, env, version)
	if err != nil {
		return domain.Release{}, err
	}
	if !ok {
		return domain.Release{}, domain.ErrNotFound("release not found")
	}
	return rel, nil
}

// ListReleases lists recent releases newest first.
func (s *Service) ListReleases(ctx context.Context, appID, env string, limit int) ([]domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	return s.store.ListReleases(ctx, appID, env, limit)
}

// ListAudit queries the app's wake audit trail.
func (s *Service) ListAudit(ctx context.Context, appID string, q wake.Query) (wake.Page, error) {
	if s.audit == nil {
		return wake.Page{}, nil
	}
	return s.audit.Query(ctx, appID, q)
}

func (s *Service) recordAudit(ctx context.Context, e AuditEvent) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Record(ctx, e)
}
