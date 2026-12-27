// Package events implements event schema governance, batched ingestion with
// idempotent deduplication and PII redaction, identity aliasing, metric
// rollups, and S3/R2/MinIO cold archival.
package events

import (
	"context"
	"io"
	"iter"
	"time"

	"github.com/luminyra/mast/event"
	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/events"
)

// Position is a place in a list that runs from the newest: an item's time
// and, among those of the same time, its ID.
type Position struct {
	At time.Time
	ID string
}

// Audit reuses the flags audit port for unified wake logging.
type (
	Audit      = appflags.Audit
	AuditEvent = appflags.AuditEvent
	Actor      = appflags.Actor
)

// Store persists schemas, raw events, ingest error records, identity aliases,
// and pre-aggregated metric rollups.
type Store interface {
	ErasureStore

	Tx(ctx context.Context, fn func(ctx context.Context) error) error

	UpsertSchema(ctx context.Context, s domain.Schema) error
	GetSchema(ctx context.Context, appID, name string) (domain.Schema, bool, error)
	ListSchemas(ctx context.Context, appID string) ([]domain.Schema, error)
	DeleteSchema(ctx context.Context, appID, name string) (bool, error)

	// InsertEvents stores the events of batch whose app and event ID are
	// not stored yet, and returns those.
	InsertEvents(ctx context.Context, batch []domain.Event) ([]domain.Event, error)
	RecordIngestErrors(ctx context.Context, errs []domain.IngestError) error

	// DeleteIngestErrors deletes those recorded before a time.
	DeleteIngestErrors(ctx context.Context, before time.Time) error

	// UpsertAlias links a's anonymous ID to its subject. The time of an
	// earlier link stays, for what came since to stay nobody's.
	UpsertAlias(ctx context.Context, a domain.Alias) error
	// ClaimAlias is UpsertAlias that leaves the alias of another subject as
	// it is and reports false.
	ClaimAlias(ctx context.Context, a domain.Alias) (bool, error)
	// ResolveAliases returns the subject of each of anonymousIDs that has one.
	ResolveAliases(ctx context.Context, appID string, anonymousIDs []string) (map[string]string, error)

	// ListRecentEvents takes as subjectID a user, or anon:<ID> for what
	// carries an anonymous ID.
	ListRecentEvents(ctx context.Context, appID, env, name, subjectID string, before Position, limit int) ([]domain.Event, error)
	ListIngestErrors(ctx context.Context, appID string, before Position, limit int) ([]domain.IngestError, error)

	// RollUp counts the buckets of g that events reached since the last
	// RollUp, whenever the events occurred, and returns how many there were.
	RollUp(ctx context.Context, g domain.Granularity, now time.Time) (int, error)
	QueryMetricSeries(ctx context.Context, appID, env, eventName string, g domain.Granularity, start, end time.Time) ([]domain.MetricPoint, error)

	// CountedTo returns up to when both series count what arrived, or the
	// zero time before the first RollUp of either.
	CountedTo(ctx context.Context) (time.Time, error)
	// StartArchive notes that events before a time are being archived, so
	// that metrics are no longer counted from what is left of them.
	StartArchive(ctx context.Context, before time.Time) error
	// ListArchiveBatch returns the next events after the given one that
	// occurred before a time and that no running or paused experiment needs.
	ListArchiveBatch(ctx context.Context, before time.Time, after domain.Event, limit int) ([]domain.Event, error)
	// LockEvents returns those of eventIDs that are still stored, as they are
	// now, and holds them until the transaction ends.
	LockEvents(ctx context.Context, appID string, eventIDs []string) (map[string]domain.Event, error)
	DeleteArchivedEvents(ctx context.Context, appID string, eventIDs []string) error

	// EmptyApp deletes up to limit rows of what is stored of an app that mast does
	// not serve, its flags, experiments and events among it, and returns how many
	// it did: none for an app that is served.
	EmptyApp(ctx context.Context, appID string, limit int) (int, error)
}

// Archive keeps cold event batches in S3-compatible object storage (silo).
type Archive interface {
	PutObject(ctx context.Context, key string, contentType string, r io.Reader, size int64) error
	// ListObjects returns the keys with prefix that come after one, in order.
	ListObjects(ctx context.Context, prefix, after string) iter.Seq2[string, error]
	GetObject(ctx context.Context, key string) (io.ReadCloser, error)
	// DeleteObject deletes an object, and does nothing when there is none.
	DeleteObject(ctx context.Context, key string) error
}

// RateLimiter caps how many events are taken.
type RateLimiter interface {
	// Allow counts n events towards limit, which each key has for itself.
	Allow(ctx context.Context, limit Limit, key string, n int) (bool, error)
}

// Limit is one of the limits on how many events are taken.
type Limit string

// The limits. Backends, users and visitors have a total each, so that none of
// them uses up what another may report.
const (
	LimitBackend  Limit = "backend"  // of an app: all that its backends report
	LimitUsers    Limit = "users"    // of an app: all of its users together
	LimitVisitors Limit = "visitors" // of an app: all without a token together
	LimitClient   Limit = "client"   // of a single user or address
)

// Publisher forwards accepted, redacted events to NATS JetStream / webhooks.
type Publisher interface {
	PublishEventsIngested(ctx context.Context, batch []event.EventIngestedData) error
}

// IDGen issues unique time-ordered string IDs.
type IDGen interface {
	Next() (string, error)
}
