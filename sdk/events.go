package mast

import (
	"context"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
	"github.com/luminyra/mast/event"
)

// Events are the functions told of what mast sends, by webhook or over NATS:
// Webhook takes them for the one, Dove and NewConsumer for the other.
//
// A function that returns an error has mast, or the broker, send the event
// again later. The same event may arrive twice, always with the same ID: drop
// one already handled. A nil function drops its events, and so are types that
// mast adds later.
type Events struct {
	// AppID is the app that the receiver serves. An event of any other fails
	// with event.ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID string
	// ReleasePublished is told of a new version of an environment's flags.
	ReleasePublished func(ctx context.Context, m event.Message[event.ReleasePublishedData]) error
	// FlagKilled is told of a flag turned off for everybody, or restored.
	FlagKilled func(ctx context.Context, m event.Message[event.FlagKilledData]) error
	// ExperimentConcluded is told of the end of an experiment.
	ExperimentConcluded func(ctx context.Context, m event.Message[event.ExperimentConcludedData]) error
	// EventIngested is told of each event that mast took, as it stored it.
	EventIngested func(ctx context.Context, m event.Message[event.EventIngestedData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event, or one of an app other than AppID, is an
// error matching event.ErrMalformed.
func (e Events) Handle(ctx context.Context, id string, body []byte) error {
	t, err := event.TypeOf(body)
	if err != nil {
		return err
	}
	if err := envelope.ForApp(body, e.AppID); err != nil {
		return err
	}
	switch t {
	case event.ReleasePublished:
		return envelope.Deliver(ctx, id, body, e.ReleasePublished)
	case event.FlagKilled:
		return envelope.Deliver(ctx, id, body, e.FlagKilled)
	case event.ExperimentConcluded:
		return envelope.Deliver(ctx, id, body, e.ExperimentConcluded)
	case event.EventIngested:
		return envelope.Deliver(ctx, id, body, e.EventIngested)
	}
	return nil
}

// Dove returns a dove handler of the events that mast publishes to NATS,
// whose message ID is the event's ID. A body that is not an event can never
// be handled, so its error is marked dove.Permanent.
func (e Events) Dove() dove.Handler { return dove.EventHandler(e.Handle, event.ErrMalformed) }

// NewConsumer returns a consumer that gives the events of src to e, such as a
// subscription of dove/nats to Subjects("", app). Start it, or run it with
// srv.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, e.Dove(), cfg)
}

// Subjects returns the NATS subject filter of every event that mast publishes
// of app under prefix, its events.subject_prefix: such as
// mast.events.<app>.>. An empty prefix means event.DefaultSubjectPrefix, and
// an empty app takes every app's.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }
