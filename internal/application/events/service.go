package events

import (
	"fmt"
	"sync/atomic"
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

type fallbackIDGen struct{ seq atomic.Int64 }

func (g *fallbackIDGen) Next() (string, error) {
	return fmt.Sprintf("ev-%d-%d", time.Now().UTC().UnixNano(), g.seq.Add(1)), nil
}

// New constructs an events Service. A nil audit records nothing.
func New(store Store, archive Archive, limiter RateLimiter, publisher Publisher, ids IDGen, audit Audit) *Service {
	if ids == nil {
		ids = &fallbackIDGen{}
	}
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
