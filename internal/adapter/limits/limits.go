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
	app, client *resil.SharedLimiter
}

var _ appevents.RateLimiter = (*Limiter)(nil)

// Config is how many events are taken in a window. 0 sets no limit.
type Config struct {
	App    int // of an app
	Client int // of one user or address
	Window time.Duration
}

// New returns shared ingest limiters counting against store. They book a
// hundredth of the limit at a time, 100 events at most, rather than each event
// on its own: a replica may leave up to that many unused in a window.
func New(store resil.CounterStore, cfg Config, onError func(error)) (*Limiter, error) {
	limiter := func(name string, limit int) (*resil.SharedLimiter, error) {
		if limit <= 0 || cfg.Window <= 0 {
			return nil, nil
		}
		return resil.NewSharedLimiter(store, name, resil.SharedLimiterConfig{
			Limit:        limit,
			Window:       cfg.Window,
			Batch:        min(limit/100, 100),
			OnStoreError: onError,
		})
	}
	app, err := limiter("mast.ingest", cfg.App)
	if err != nil {
		return nil, err
	}
	client, err := limiter("mast.client", cfg.Client)
	if err != nil {
		return nil, err
	}
	return &Limiter{app: app, client: client}, nil
}

// Allow checks whether the app of key may report n more events.
func (l *Limiter) Allow(ctx context.Context, key string, n int) (bool, error) {
	return allow(ctx, l.app, key, n), nil
}

// AllowClient checks whether the client of key may.
func (l *Limiter) AllowClient(ctx context.Context, key string, n int) (bool, error) {
	return allow(ctx, l.client, key, n), nil
}

func allow(ctx context.Context, l *resil.SharedLimiter, key string, n int) bool {
	if l == nil {
		return true
	}
	for range max(n, 1) {
		if !l.Allow(ctx, key) {
			return false
		}
	}
	return true
}
