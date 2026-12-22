package mast

import (
	"context"
	"io"
	"net/http"

	"github.com/luminyra/hail"
	"github.com/luminyra/mast/api/event"
)

const maxWebhookBody = 1 << 20

// WebhookHandlers dispatches verified Standard Webhooks from mast by event type.
type WebhookHandlers struct {
	ReleasePublished    func(ctx context.Context, m event.Message[event.ReleasePublishedData]) error
	FlagKilled          func(ctx context.Context, m event.Message[event.FlagKilledData]) error
	ExperimentConcluded func(ctx context.Context, m event.Message[event.ExperimentConcludedData]) error
	EventIngested       func(ctx context.Context, m event.Message[event.EventIngestedData]) error
}

// VerifyAndDispatch verifies the Standard Webhooks signature against secrets
// and invokes the matching handler.
func VerifyAndDispatch(r *http.Request, secrets []hail.Secret, h WebhookHandlers) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBody))
	if err != nil {
		return err
	}
	if err := hail.Verify(r.Header, body, secrets...); err != nil {
		return err
	}
	id := r.Header.Get(hail.HeaderID)
	typ, err := event.TypeOf(body)
	if err != nil {
		return err
	}
	switch typ {
	case event.ReleasePublished:
		if h.ReleasePublished == nil {
			return nil
		}
		m, err := event.Decode[event.ReleasePublishedData](id, body)
		if err != nil {
			return err
		}
		return h.ReleasePublished(r.Context(), m)
	case event.FlagKilled:
		if h.FlagKilled == nil {
			return nil
		}
		m, err := event.Decode[event.FlagKilledData](id, body)
		if err != nil {
			return err
		}
		return h.FlagKilled(r.Context(), m)
	case event.ExperimentConcluded:
		if h.ExperimentConcluded == nil {
			return nil
		}
		m, err := event.Decode[event.ExperimentConcludedData](id, body)
		if err != nil {
			return err
		}
		return h.ExperimentConcluded(r.Context(), m)
	case event.EventIngested:
		if h.EventIngested == nil {
			return nil
		}
		m, err := event.Decode[event.EventIngestedData](id, body)
		if err != nil {
			return err
		}
		return h.EventIngested(r.Context(), m)
	default:
		return nil
	}
}
