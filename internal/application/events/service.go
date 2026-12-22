package events

import (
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
