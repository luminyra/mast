package events

import (
	"context"
	"sync"
	"time"

	"github.com/luminyra/writ"
)

// Service orchestrates event governance, ingestion, rollups, and archival.
type Service struct {
	// Layers are the outermost writ middleware layers applied to every write
	// command (e.g., otelwrit tracing/metrics and writ.Log).
	Layers []writ.Layer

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

	cmdOnce sync.Once
	cmd     commands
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
