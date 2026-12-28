package experiments

import (
	"context"
	"sync"
	"time"

	"github.com/luminyra/writ"
)

// Service orchestrates A/B experiment lifecycle and statistical computation.
type Service struct {
	// Layers are the outermost writ middleware layers applied to every write
	// command (e.g., otelwrit tracing/metrics and writ.Log).
	Layers []writ.Layer

	store     Store
	reader    ExposureEventReader
	audit     Audit
	publisher Publisher
	ids       IDGen
	now       func() time.Time

	cmdOnce sync.Once
	cmd     commands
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
