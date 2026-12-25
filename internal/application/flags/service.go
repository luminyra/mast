package flags

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/wake"
)

// DefaultInstanceTTL is the InstanceTTL of a new Service.
const DefaultInstanceTTL = 2 * time.Minute

// Service orchestrates flag control-plane use cases.
type Service struct {
	// InstanceTTL is how long after its last report an instance is still
	// listed. The SDK reports with every poll, which takes up to 55 seconds.
	InstanceTTL time.Duration
	// Logger is told of releases that cannot be served. Nil is slog.Default().
	Logger *slog.Logger

	store     Store
	audit     Audit
	publisher Publisher
	hub       *Hub
	now       NowFunc

	mu   sync.RWMutex
	live map[string]view // by hubKey, the latest release last used

	stale map[string]*stale // by hubKey, under mu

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
		live:        map[string]view{},
		stale:       map[string]*stale{},
		ending:      make(chan struct{}),
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the clock for deterministic tests.
func (s *Service) SetClock(fn NowFunc) { s.now = fn }

// GetRelease returns a version, Unreadable when it is, or the one in use when
// version == 0: the latest with the flags killed that were killed since, or while
// that cannot be read the last one that can. If no release has been published yet
// for (appID, env), version 0 with an empty document is returned.
func (s *Service) GetRelease(ctx context.Context, appID, env string, version int64) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	if version == 0 {
		v, err := s.latest(ctx, appID, env, true)
		if err != nil {
			return domain.Release{}, err
		}
		if v.flags == nil {
			return domain.Release{}, v.errUnreadable("no flags are served")
		}
		rel := v.release
		rel.KilledBeside = v.noted
		return rel, nil
	}
	rel, ok, err := s.store.GetRelease(ctx, appID, env, version)
	if err != nil && !errors.Is(err, domain.ErrUnreadable) {
		return domain.Release{}, err
	}
	if err == nil && !ok {
		return domain.Release{}, fault.NotFound("release not found")
	}
	if rel.Unreadable {
		if rel.Flags, err = s.releasedFlags(ctx, appID, env, version); err != nil {
			return domain.Release{}, err
		}
	}
	return rel, nil
}

// releasedFlags returns the flags of a release that cannot be read, by key. For
// the latest it says which are killed now, for one before which were then.
func (s *Service) releasedFlags(ctx context.Context, appID, env string, version int64) ([]domain.ReleasedFlag, error) {
	in, err := s.store.ReleasedFlags(ctx, appID, env, version)
	if err != nil {
		return nil, err
	}
	v, err := s.latest(ctx, appID, env, false)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReleasedFlag, 0, len(in))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		killed := in[key]
		if v.unreadable == version {
			killed = slices.Contains(v.killed, key)
		}
		out = append(out, domain.ReleasedFlag{Key: key, Killed: killed})
	}
	return out, nil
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
