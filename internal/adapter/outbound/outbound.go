// Package outbound stages mast integration events in a dove/outbox table
// (for NATS JetStream) and queues matching app webhooks in hail, inside the
// caller's PostgreSQL transaction.
package outbound

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/api/event"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Enqueuer abstracts *hail.Queue for transactional webhook staging.
type Enqueuer interface {
	Enqueue(ctx context.Context, tx *sql.Tx, events ...hail.Event) error
}

// Publisher implements the flags, events, and experiments outbound Publisher ports.
type Publisher struct {
	DB      *cask.DB
	Outbox  *outbox.Outbox
	Queue   Enqueuer
	Prefix  string
	Accepts func(app string, t event.Type) bool
	IDs     func() (string, error)
}

var (
	_ appflags.Publisher  = (*Publisher)(nil)
	_ appevents.Publisher = (*Publisher)(nil)
	_ appexp.Publisher    = (*Publisher)(nil)
)

func (p *Publisher) PublishRelease(ctx context.Context, d event.ReleasePublishedData) error {
	return p.stage(ctx, d.AppID, d.Env, d.Env, event.ReleasePublished, d)
}

func (p *Publisher) PublishFlagKilled(ctx context.Context, d event.FlagKilledData) error {
	return p.stage(ctx, d.AppID, d.Env, d.FlagKey, event.FlagKilled, d)
}

func (p *Publisher) PublishExperimentConcluded(ctx context.Context, d event.ExperimentConcludedData) error {
	return p.stage(ctx, d.AppID, d.Env, d.ExperimentID, event.ExperimentConcluded, d)
}

func (p *Publisher) PublishEventIngested(ctx context.Context, d event.EventIngestedData) error {
	key := d.SubjectID
	if key == "" {
		key = d.AnonymousID
	}
	return p.stage(ctx, d.AppID, d.Env, key, event.EventIngested, d)
}

func (p *Publisher) stage(ctx context.Context, appID, env, key string, typ event.Type, data any) error {
	now := time.Now().UTC()
	var id string
	if p.IDs != nil {
		var err error
		id, err = p.IDs()
		if err != nil {
			return err
		}
	}
	payload, err := json.Marshal(event.Message[any]{
		Type:      typ,
		AppID:     appID,
		Timestamp: now,
		Data:      data,
	})
	if err != nil {
		return err
	}
	if p.Outbox != nil && p.DB != nil {
		tx := p.DB.TxOf(ctx)
		msg := dove.Message{
			ID:      id,
			Topic:   event.Subject(p.Prefix, appID, typ),
			Key:     appID + "\x00" + key,
			Payload: payload,
			Time:    now,
			Headers: map[string]string{
				dove.HeaderContentType: "application/json",
				event.HeaderType:       string(typ),
				event.HeaderApp:        appID,
				event.HeaderEnv:        env,
			},
		}
		if tx != nil {
			if err := p.Outbox.Publisher(tx).Publish(ctx, msg); err != nil {
				return err
			}
			p.DB.AfterCommit(ctx, func(context.Context) { p.Outbox.Wake() })
		} else {
			if err := p.DB.Tx(ctx, func(ctx context.Context) error {
				return p.Outbox.Publisher(p.DB.TxOf(ctx)).Publish(ctx, msg)
			}); err != nil {
				return err
			}
			p.Outbox.Wake()
		}
	}
	if p.Queue != nil && p.Accepts != nil && p.Accepts(appID, typ) {
		return p.Queue.Enqueue(ctx, nil, hail.Event{
			ID:      id,
			Tenant:  appID,
			Key:     key,
			Type:    string(typ),
			Payload: payload,
		})
	}
	return nil
}

// StreamPublisher ensures the JetStream stream exists before publishing.
type StreamPublisher struct {
	Next   dove.Publisher
	Ensure func(context.Context) error
	ready  atomic.Bool
}

func (p *StreamPublisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	if !p.ready.Load() {
		if err := p.Ensure(ctx); err != nil {
			return err
		}
		p.ready.Store(true)
	}
	err := p.Next.Publish(ctx, msgs...)
	if errors.Is(err, jetstream.ErrNoStreamResponse) || errors.Is(err, nats.ErrNoResponders) {
		p.ready.Store(false)
	}
	return err
}

func (p *StreamPublisher) System() string { return "nats" }

// EnsureStream creates mast's JetStream stream if absent.
func EnsureStream(ctx context.Context, js jetstream.JetStream, name, prefix string, maxAge time.Duration) error {
	_, err := js.Stream(ctx, name)
	if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return err
	}
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:        name,
		Description: "mast events: flag releases, kill switches, experiment conclusions, and ingested events",
		Subjects:    []string{prefix + ".>"},
		MaxAge:      maxAge,
		Storage:     jetstream.FileStorage,
		Duplicates:  2 * time.Minute,
	})
	if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
		return nil
	}
	return err
}
