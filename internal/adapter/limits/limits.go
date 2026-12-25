// Package limits enforces shared event ingest rate limits via resil.
package limits

import (
	"context"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/resil"
)

// Limiter implements application/events.RateLimiter using resil.SharedLimiter.
type Limiter struct {
	limits map[appevents.Limit]*resil.SharedLimiter // but for those of 0
}

var _ appevents.RateLimiter = (*Limiter)(nil)

// Config is how many events are taken in a window. 0 sets no limit.
type Config struct {
	Backend  int // of an app
	Users    int // of an app
	Visitors int // of an app
	Client   int // of one user or address
	Window   time.Duration
}

// New returns shared ingest limiters counting against store. They book a
// hundredth of the limit at a time, 100 events at most, rather than each event
// on its own: a replica may leave up to that many unused in a window.
func New(store resil.CounterStore, cfg Config, onError func(error)) (*Limiter, error) {
	l := &Limiter{limits: map[appevents.Limit]*resil.SharedLimiter{}}
	for name, limit := range map[appevents.Limit]int{
		appevents.LimitBackend:  cfg.Backend,
		appevents.LimitUsers:    cfg.Users,
		appevents.LimitVisitors: cfg.Visitors,
		appevents.LimitClient:   cfg.Client,
	} {
		if limit <= 0 || cfg.Window <= 0 {
			continue
		}
		shared, err := resil.NewSharedLimiter(store, "mast."+string(name), resil.SharedLimiterConfig{
			Limit:        limit,
			Window:       cfg.Window,
			Batch:        min(limit/100, 100),
			OnStoreError: onError,
		})
		if err != nil {
			return nil, err
		}
		l.limits[name] = shared
	}
	return l, nil
}

// Allow checks whether key may report n more events under limit.
func (l *Limiter) Allow(ctx context.Context, limit appevents.Limit, key string, n int) (bool, error) {
	shared := l.limits[limit]
	if shared == nil {
		return true, nil
	}
	for range max(n, 1) {
		if !shared.Allow(ctx, key) {
			return false, nil
		}
	}
	return true, nil
}
