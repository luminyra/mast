// Package flags implements the feature flag control-plane use cases: draft
// editing, versioned release publishing, rollback, kill switches, evaluation,
// client snapshots, long-poll synchronization, and instance reporting.
package flags

import (
	"context"
	"sync"
	"time"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/wake"
)

// Store persists flag drafts, immutable releases, and instance heartbeats.
type Store interface {
	// Tx runs fn in a transaction, one at a time for each app and
	// environment, so that what fn reads is still so when it writes.
	Tx(ctx context.Context, appID, env string, fn func(ctx context.Context) error) error

	// ListEnvs returns the environments that the app has anything in, by name.
	ListEnvs(ctx context.Context, appID string) ([]string, error)

	// GetDraft returns the draft, if there is one. When its document cannot be
	// read, the error matches domain.ErrUnreadable, and the draft is there
	// without it.
	GetDraft(ctx context.Context, appID, env string) (domain.Draft, bool, error)
	// SaveDraft returns the draft's new revision, never used before.
	SaveDraft(ctx context.Context, d domain.Draft) (int64, error)
	DeleteDraft(ctx context.Context, appID, env string) (bool, error)

	// Latest returns which release is the latest, and the kills beside it.
	Latest(ctx context.Context, appID, env string) (Latest, error)
	// GetRelease returns a release. When its document cannot be read, the error
	// matches domain.ErrUnreadable, and the release is there without it.
	GetRelease(ctx context.Context, appID, env string, version int64) (domain.Release, bool, error)
	// ListReleases returns the releases before a version, the newest first, and
	// those that cannot be read as Unreadable.
	ListReleases(ctx context.Context, appID, env string, before int64, limit int) ([]domain.Release, error)
	CreateRelease(ctx context.Context, r domain.Release) error
	// KilledWhenLastReleased returns those of keys whose flag was killed in
	// the latest release that has it.
	KilledWhenLastReleased(ctx context.Context, appID, env string, keys []string) ([]string, error)
	// ReleasedFlags returns the flags of a release and whether each is killed,
	// as far as the database can tell: also of one that cannot be read.
	ReleasedFlags(ctx context.Context, appID, env string, version int64) (map[string]bool, error)
	// AddKill notes that a flag is killed, which no release says. DeleteKills
	// takes such notes back.
	AddKill(ctx context.Context, k Kill) error
	DeleteKills(ctx context.Context, appID, env string, keys []string) error

	UpsertInstance(ctx context.Context, st domain.InstanceStatus) error
	// ListInstances returns the instances heard of since a time, and
	// DeleteInstances removes those that were not.
	ListInstances(ctx context.Context, appID, env string, since time.Time) ([]domain.InstanceStatus, error)
	DeleteInstances(ctx context.Context, before time.Time) error
}

// Latest is how an environment stands in the database.
type Latest struct {
	// Version is of the latest release, 0 before the first.
	Version int64
	// Kills are the flags that were killed while the latest release could not be
	// read, sorted, until a release has them.
	Kills []string
}

// Kill is a kill that no release has.
type Kill struct {
	AppID, Env, Flag string
	Comment, By      string
	At               time.Time
}

// AuditEvent is written to the tamper-evident wake audit trail.
type AuditEvent struct {
	App        string
	ActorKind  string
	ActorID    string
	Action     string
	Resource   string
	ResourceID string
	Outcome    string
	Reason     string
	Attrs      map[string]any
}

// Audit records and queries tamper-evident audit logs.
type Audit interface {
	Record(ctx context.Context, e AuditEvent) error
	Query(ctx context.Context, app string, q wake.Query) (wake.Page, error)
}

// Publisher stages integration events in the same database transaction.
type Publisher interface {
	PublishRelease(ctx context.Context, d event.ReleasePublishedData) error
	PublishFlagKilled(ctx context.Context, d event.FlagKilledData) error
}

// Hub fans out release-change notifications to in-process long-poll waiters.
type Hub struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]struct{}
}

// NewHub returns an initialized release notification Hub.
func NewHub() *Hub {
	return &Hub{waiters: map[string]map[chan struct{}]struct{}{}}
}

func hubKey(appID, env string) string { return appID + "\x00" + env }

// Subscribe returns a channel closed when a new release is published for (appID, env),
// and an unsubscribe function.
func (h *Hub) Subscribe(appID, env string) (<-chan struct{}, func()) {
	ch := make(chan struct{})
	k := hubKey(appID, env)
	h.mu.Lock()
	if h.waiters[k] == nil {
		h.waiters[k] = map[chan struct{}]struct{}{}
	}
	h.waiters[k][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if m := h.waiters[k]; m != nil {
			delete(m, ch)
			if len(m) == 0 {
				delete(h.waiters, k)
			}
		}
		h.mu.Unlock()
	}
}

// Notify wakes every waiter currently blocked on (appID, env).
func (h *Hub) Notify(appID, env string) {
	k := hubKey(appID, env)
	h.mu.Lock()
	m := h.waiters[k]
	delete(h.waiters, k)
	h.mu.Unlock()
	for ch := range m {
		close(ch)
	}
}

// Actor identifies who invoked a control-plane mutation.
type Actor struct {
	Kind string // "user", "service", "system"
	ID   string
}

func (a Actor) norm() Actor {
	if a.Kind == "" {
		a.Kind = "service"
	}
	if a.ID == "" {
		a.ID = "system"
	}
	return a
}

// NowFunc supplies wall-clock time (injectable for tests).
type NowFunc func() time.Time
