package flags

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/luminyra/writ"
)

// DefaultInstanceTTL is the InstanceTTL of a new Service.
const DefaultInstanceTTL = 2 * time.Minute

// Service orchestrates flag control-plane use cases.
type Service struct {
	// InstanceTTL is how long after its last report an instance is still
	// listed. The SDK reports with every poll, which takes up to 55 seconds.
	InstanceTTL time.Duration
	// Logger is told of releases that cannot be served. Nil is slog.Default().
	Logger *slog.Logger
	// Layers are the outermost writ middleware layers applied to every write
	// command (e.g., otelwrit tracing/metrics and writ.Log).
	Layers []writ.Layer

	store     Store
	audit     Audit
	publisher Publisher
	hub       *Hub
	now       NowFunc

	mu   sync.RWMutex
	live map[string]view // by hubKey, the latest release last used

	stale map[string]*stale // by hubKey, under mu

	ending   chan struct{} // closed by EndPolls
	endPolls sync.Once

	cmdOnce sync.Once
	cmd     commands
}

// New constructs a flags Service.
func New(store Store, audit Audit, publisher Publisher, hub *Hub) *Service {
	if hub == nil {
		hub = NewHub()
	}
	return &Service{
		InstanceTTL: DefaultInstanceTTL,
		store:       store,
		audit:       audit,
		publisher:   publisher,
		hub:         hub,
		live:        map[string]view{},
		stale:       map[string]*stale{},
		ending:      make(chan struct{}),
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the clock for deterministic tests.
func (s *Service) SetClock(fn NowFunc) { s.now = fn }

func (s *Service) recordAudit(ctx context.Context, e AuditEvent) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Record(ctx, e)
}
