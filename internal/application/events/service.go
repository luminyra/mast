package events

import (
	"context"
	"time"
)

// Service orchestrates event governance, ingestion, rollups, and archival.
type Service struct {
	store     Store
	archive   Archive
	limiter   RateLimiter
	publisher Publisher
	ids       IDGen
	audit     Audit
	now       func() time.Time

	// EraseBatch is how many events EraseStored looks at in a transaction.
	// Zero means 1000.
	EraseBatch int
	// Unreadable, when set, is told of each object of the archive that
	// EraseArchived has to leave as it is.
	Unreadable func(ctx context.Context, key string, err error)
}

// New constructs an events Service. A nil audit records nothing.
func New(store Store, archive Archive, limiter RateLimiter, publisher Publisher, ids IDGen, audit Audit) *Service {
	return &Service{
		store:     store,
		archive:   archive,
		limiter:   limiter,
		publisher: publisher,
		ids:       ids,
		audit:     audit,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides wall-clock time for deterministic tests.
func (s *Service) SetClock(fn func() time.Time) { s.now = fn }
