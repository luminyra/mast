package flags

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

// DefaultInstanceTTL is the InstanceTTL of a new Service.
const DefaultInstanceTTL = 2 * time.Minute

// Service orchestrates flag control-plane use cases.
type Service struct {
	// InstanceTTL is how long after its last report an instance is still
	// listed. The SDK reports with every poll, which takes up to 55 seconds.
	InstanceTTL time.Duration

	store     Store
	audit     Audit
	publisher Publisher
	hub       *Hub
	now       NowFunc

	mu   sync.RWMutex
	live map[string]live // by hubKey, the latest release last used

	toldStale atomic.Int64 // when the log last told of a stale release

	ending   chan struct{} // closed by EndPolls
	endPolls sync.Once
}

// New constructs a flags Service.
func New(store Store, audit Audit, publisher Publisher, hub *Hub) *Service {
	if hub == nil {
		hub = NewHub()
	}
	return &Service{
		InstanceTTL: DefaultInstanceTTL,
		store:       store,
		audit:       audit,
		publisher:   publisher,
		hub:         hub,
		live:        map[string]live{},
		ending:      make(chan struct{}),
		now:         func() time.Time { return time.Now().UTC() },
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
		return domain.Release{}, fault.NotFound("release not found")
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
	l, ok := s.known(key)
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

func (s *Service) known(key string) (live, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.live[key]
	return l, ok
}

const (
	// askLatest is how long serving waits for the database while it has a
	// release to go on with, and tellStale how often the log says that it does.
	askLatest = 2 * time.Second
	tellStale = time.Minute
)

// serving returns the release to evaluate flags with: the latest or, while the
// database cannot say which that is, the one that this replica used last. An
// environment that it has not served before is an error then: without one, all
// flags would look as if there were none.
func (s *Service) serving(ctx context.Context, appID, env string) (live, error) {
	last, ok := s.known(hubKey(appID, env))
	if !ok {
		return s.latest(ctx, appID, env)
	}
	ask, cancel := context.WithTimeout(ctx, askLatest)
	defer cancel()
	l, err := s.latest(ask, appID, env)
	if err == nil || ctx.Err() != nil {
		return l, err
	}
	now := time.Now().UnixNano()
	if told := s.toldStale.Load(); now-told > int64(tellStale) && s.toldStale.CompareAndSwap(told, now) {
		slog.WarnContext(ctx, "the latest release cannot be read; flags are answered with the one in memory", slog.String("app", appID), slog.String("env", env), slog.Any("error", err))
	}
	return last, nil
}

// ListReleases returns a page of releases, the newest first, and the token
// of the next page, empty on the last.
func (s *Service) ListReleases(ctx context.Context, appID, env, pageToken string, limit int) ([]domain.Release, string, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, "", err
	}
	before := int64(math.MaxInt64)
	if pageToken != "" {
		var err error
		if before, err = strconv.ParseInt(pageToken, 10, 64); err != nil {
			return nil, "", fault.Invalid("invalid page_token", nil)
		}
	}
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, 100)
	// One more tells whether there is another page.
	list, err := s.store.ListReleases(ctx, appID, env, before, limit+1)
	if err != nil || len(list) <= limit {
		return list, "", err
	}
	list = list[:limit]
	return list, strconv.FormatInt(list[limit-1].Version, 10), nil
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
