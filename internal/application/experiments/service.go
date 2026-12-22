package experiments

import (
	"context"
	"time"
)

// Service orchestrates A/B experiment lifecycle and statistical computation.
type Service struct {
	store     Store
	reader    ExposureEventReader
	audit     Audit
	publisher Publisher
	ids       IDGen
	now       func() time.Time
}

// New constructs an experiments Service.
func New(store Store, reader ExposureEventReader, audit Audit, publisher Publisher, ids IDGen) *Service {
	return &Service{
		store:     store,
		reader:    reader,
		audit:     audit,
		publisher: publisher,
		ids:       ids,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides wall-clock time for deterministic tests.
func (s *Service) SetClock(fn func() time.Time) { s.now = fn }

func (s *Service) recordAudit(ctx context.Context, e AuditEvent) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Record(ctx, e)
}
