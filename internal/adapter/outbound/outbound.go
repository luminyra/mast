// Package outbound stages mast integration events in a dove/outbox table
// (for NATS JetStream) and queues matching app webhooks in hail, inside the
// caller's PostgreSQL transaction.
package outbound

import (
	"cmp"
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
	return p.stage(ctx, d.AppID, event.ReleasePublished, item{d.Env, d.Env, d})
}

func (p *Publisher) PublishFlagKilled(ctx context.Context, d event.FlagKilledData) error {
	return p.stage(ctx, d.AppID, event.FlagKilled, item{d.Env, d.FlagKey, d})
}

func (p *Publisher) PublishExperimentConcluded(ctx context.Context, d event.ExperimentConcludedData) error {
	return p.stage(ctx, d.AppID, event.ExperimentConcluded, item{d.Env, d.ExperimentID, d})
}

// PublishEventsIngested stages batch, which is of one app.
func (p *Publisher) PublishEventsIngested(ctx context.Context, batch []event.EventIngestedData) error {
	if len(batch) == 0 {
		return nil
	}
	items := make([]item, len(batch))
	for i, d := range batch {
		items[i] = item{d.Env, cmp.Or(d.SubjectID, d.AnonymousID), d}
	}
	return p.stage(ctx, batch[0].AppID, event.EventIngested, items...)
}

// item is an event to stage: its data, and the key that orders it among
// others.
type item struct {
	env, key string
	data     any
}

// stage writes the events of type typ that app gets to the outbox and to the
// app's webhook queue, all at once.
func (p *Publisher) stage(ctx context.Context, appID string, typ event.Type, items ...item) error {
	toStream := p.Outbox != nil && p.DB != nil
	toWebhook := p.Queue != nil && p.Accepts != nil && p.Accepts(appID, typ)
	if !toStream && !toWebhook {
		return nil
	}
	now := time.Now().UTC()
	msgs := make([]dove.Message, 0, len(items))
	hooks := make([]hail.Event, 0, len(items))
	for _, it := range items {
		var id string
		if p.IDs != nil {
			var err error
			if id, err = p.IDs(); err != nil {
				return err
			}
		}
		payload, err := json.Marshal(event.Message[any]{Type: typ, AppID: appID, Timestamp: now, Data: it.data})
		if err != nil {
			return err
		}
		msgs = append(msgs, dove.Message{
			ID:      id,
			Topic:   event.Subject(p.Prefix, appID, typ),
			Key:     appID + "\x00" + it.key,
			Payload: payload,
			Time:    now,
			Headers: map[string]string{
				dove.HeaderContentType: "application/json",
				event.HeaderType:       string(typ),
				event.HeaderApp:        appID,
				event.HeaderEnv:        it.env,
			},
		})
		hooks = append(hooks, hail.Event{ID: id, Tenant: appID, Key: it.key, Type: string(typ), Payload: payload})
	}
	if toStream {
		if err := p.DB.Tx(ctx, func(ctx context.Context) error {
			p.DB.AfterCommit(ctx, func(context.Context) { p.Outbox.Wake() })
			return p.Outbox.Publisher(p.DB.TxOf(ctx)).Publish(ctx, msgs...)
		}); err != nil {
			return err
		}
	}
	if toWebhook {
		return p.Queue.Enqueue(ctx, nil, hooks...)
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
