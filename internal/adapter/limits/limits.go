// Package limits enforces shared per-app event ingest rate limits via resil.
package limits

import (
	"context"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/resil"
)

// Limiter implements application/events.RateLimiter using resil.SharedLimiter.
type Limiter struct {
	shared *resil.SharedLimiter
}

var _ appevents.RateLimiter = (*Limiter)(nil)

// New returns a shared ingest limiter counting against store.
func New(store resil.CounterStore, limit int, window time.Duration, onError func(error)) (*Limiter, error) {
	if limit <= 0 || window <= 0 {
		return nil, nil
	}
	sl, err := resil.NewSharedLimiter(store, "mast.ingest", resil.SharedLimiterConfig{
		Limit:        limit,
		Window:       window,
		OnStoreError: onError,
	})
	if err != nil {
		return nil, err
	}
	return &Limiter{shared: sl}, nil
}

// Allow checks whether key may consume n tokens.
func (l *Limiter) Allow(ctx context.Context, key string, n int) (bool, error) {
	if l == nil || l.shared == nil {
		return true, nil
	}
	for range max(n, 1) {
		if !l.shared.Allow(ctx, key) {
			return false, nil
		}
	}
	return true, nil
}
