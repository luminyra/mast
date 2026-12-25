package mast

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/luminyra/dove/envelope"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/resil"
)

// Events handles mast's events, each kind with its function; a nil one drops
// its events. Deliveries come at least once: drop an event whose ID was
// handled. Return an error to have the event delivered again.
type Events struct {
	// AppID is the app that the receiver serves. An event of any other fails
	// with event.ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID               string
	ReleasePublished    func(ctx context.Context, m event.Message[event.ReleasePublishedData]) error
	FlagKilled          func(ctx context.Context, m event.Message[event.FlagKilledData]) error
	ExperimentConcluded func(ctx context.Context, m event.Message[event.ExperimentConcludedData]) error
	EventIngested       func(ctx context.Context, m event.Message[event.EventIngestedData]) error
}

// Handle handles the body of an event whose delivery ID is id. Events of
// types it does not know are dropped. A body that is not an event fails with
// an error matching event.ErrMalformed. A consumer of the stream that mast
// publishes to takes it as dove.EventHandler(events.Handle, event.ErrMalformed).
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
		return deliver(ctx, id, body, e.ReleasePublished)
	case event.FlagKilled:
		return deliver(ctx, id, body, e.FlagKilled)
	case event.ExperimentConcluded:
		return deliver(ctx, id, body, e.ExperimentConcluded)
	case event.EventIngested:
		return deliver(ctx, id, body, e.EventIngested)
	}
	return nil
}

func deliver[D any](ctx context.Context, id string, body []byte, handle func(context.Context, event.Message[D]) error) error {
	if handle == nil {
		return nil
	}
	m, err := event.Decode[D](id, body)
	if err != nil {
		return err
	}
	return handle(ctx, m)
}

// Webhook receives mast's events at an app's webhook URL.
type Webhook struct {
	Events
	// Secrets are the whsec_ secrets that may sign: the app's webhook.secret,
	// and the next one while it is rotated.
	Secrets []string
	// Logger logs the events that failed; nil means slog.Default.
	Logger *slog.Logger
}

// Handler returns the handler of the webhook URL, a hail.Receiver. It answers
// 401 to a request that mast did not sign, 413 to one over 1 MiB, 500 when
// Events fails, so that mast delivers the event again, and 204 otherwise,
// types it does not know included. An event that does not decode is logged
// and answered 204, since no retry would help.
func (w Webhook) Handler() (http.Handler, error) {
	if len(w.Secrets) == 0 {
		return nil, errors.New("mast: a webhook needs a secret")
	}
	secrets := make([]hail.Secret, len(w.Secrets))
	for i, s := range w.Secrets {
		secret, err := hail.ParseSecret(s)
		if err != nil {
			return nil, fmt.Errorf("mast: webhook secret %d: %w", i+1, err)
		}
		secrets[i] = secret
	}
	return &hail.Receiver{
		Verifier: hail.Verifier{Secrets: secrets},
		Handle: func(ctx context.Context, id string, body []byte) error {
			err := w.Handle(ctx, id, body)
			if errors.Is(err, event.ErrMalformed) {
				return resil.Stop(err)
			}
			return err
		},
		Logger: cmp.Or(w.Logger, slog.Default()).With(slog.String("source", "mast")),
	}, nil
}
