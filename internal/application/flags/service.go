package flags

import (
	"context"
	"sync"
	"time"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

// Service orchestrates flag control-plane use cases.
type Service struct {
	store     Store
	audit     Audit
	publisher Publisher
	hub       *Hub
	now       NowFunc

	mu   sync.RWMutex
	live map[string]live // by hubKey, the latest release last used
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
		live:      map[string]live{},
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

// live is a release ready to evaluate.
type live struct {
	release domain.Release
	flags   *vane.Flags
}

// latest returns the latest release, compiled: the one in memory when it
// still is the latest.
func (s *Service) latest(ctx context.Context, appID, env string) (live, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return live{}, err
	}
	version, err := s.store.LatestVersion(ctx, appID, env)
	if err != nil {
		return live{}, err
	}
	key := hubKey(appID, env)
	s.mu.RLock()
	l, ok := s.live[key]
	s.mu.RUnlock()
	if ok && l.release.Version == version {
		return l, nil
	}
	if l.release, err = s.GetRelease(ctx, appID, env, version); err != nil {
		return live{}, err
	}
	if l.flags, err = vane.New(l.release.Document, vane.Options{}); err != nil {
		return live{}, err
	}
	// An environment without a release may be any name a client sent.
	if version > 0 {
		s.mu.Lock()
		s.live[key] = l
		s.mu.Unlock()
	}
	return l, nil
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
