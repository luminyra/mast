// Package audit records mast's flag and experiment audit trails with wake,
// one hash-chained stream per app.
package audit

import (
	"context"
	"strings"

	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/wake"
)

// Wake records and queries audit entries through a wake.Recorder.
type Wake struct{ R *wake.Recorder }

var (
	_ appflags.Audit = Wake{}
	_ settings.Audit = Wake{}
)

func kind(k string) wake.Kind {
	switch k {
	case "agent":
		return wake.Agent
	case "service":
		return wake.Service
	case "system":
		return wake.System
	default:
		return wake.User
	}
}

func outcome(o string) wake.Outcome {
	switch o {
	case "denied":
		return wake.Denied
	case "failed":
		return wake.Failed
	case "pending":
		return wake.Pending
	default:
		return wake.Success
	}
}

// Record records e in app's hash-chained audit stream.
func (w Wake) Record(ctx context.Context, e appflags.AuditEvent) error {
	_, err := w.R.Record(ctx, wake.Event{
		Stream:   "app:" + e.App,
		Actor:    wake.Actor{Kind: kind(e.ActorKind), ID: e.ActorID},
		Action:   e.Action,
		Outcome:  outcome(e.Outcome),
		Reason:   e.Reason,
		Resource: wake.Resource{Type: e.Resource, ID: e.ResourceID, Parent: wake.Ref{Type: "app", ID: e.App}},
		Attrs:    e.Attrs,
	})
	return err
}

// Last returns who did action last and to which app, the latest first.
func (w Wake) Last(ctx context.Context, action string, limit int) ([]settings.Done, error) {
	page, err := w.R.Query(ctx, wake.Query{Action: action, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]settings.Done, 0, len(page.Events))
	for _, e := range page.Events {
		if app, ok := strings.CutPrefix(e.Stream, "app:"); ok {
			out = append(out, settings.Done{App: app, By: e.Actor.ID, Time: e.OccurredAt})
		}
	}
	return out, nil
}

// Query reads an app's audit stream.
func (w Wake) Query(ctx context.Context, app string, q wake.Query) (wake.Page, error) {
	q.Stream = "app:" + app
	return w.R.Query(ctx, q)
}
