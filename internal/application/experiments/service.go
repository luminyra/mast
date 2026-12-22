package experiments

import (
	"context"
	"fmt"
	"sync/atomic"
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

type fallbackID struct{ seq atomic.Int64 }

func (f *fallbackID) Next() (string, error) {
	return fmt.Sprintf("exp-%d-%d", time.Now().UTC().UnixNano(), f.seq.Add(1)), nil
}

// New constructs an experiments Service.
func New(store Store, reader ExposureEventReader, audit Audit, publisher Publisher, ids IDGen) *Service {
	if ids == nil {
		ids = &fallbackID{}
	}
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
