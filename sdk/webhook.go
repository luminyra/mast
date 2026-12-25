package mast

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/resil"
)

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
