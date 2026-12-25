// Package experiments implements A/B experiment lifecycle management and
// statistical result computation from flag exposures and product events.
package experiments

import (
	"context"
	"time"

	"github.com/luminyra/mast/event"
	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/experiments"
)

// Store persists experiment definitions and cached statistical reports.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error

	CreateExperiment(ctx context.Context, exp domain.Experiment) error
	GetExperiment(ctx context.Context, appID, env, id string) (domain.Experiment, bool, error)
	// LockExperiment is GetExperiment for a change: the experiment stays as
	// it is read until the transaction ends.
	LockExperiment(ctx context.Context, appID, env, id string) (domain.Experiment, bool, error)
	ListExperiments(ctx context.Context, appID, env string) ([]domain.Experiment, error)
	UpdateExperiment(ctx context.Context, exp domain.Experiment) error

	SaveResults(ctx context.Context, appID, env string, res domain.Results) error
	GetResults(ctx context.Context, appID, env, id string) (domain.Results, bool, error)
}

// ExposureEventReader loads exposure and outcome events for statistical evaluation.
type ExposureEventReader interface {
	// Snapshot runs fn, in which every read finds the events as they were at
	// the first. It cannot run in a transaction.
	Snapshot(ctx context.Context, fn func(ctx context.Context) error) error
	ListExposures(ctx context.Context, appID, env, flagKey string, start, end time.Time) ([]domain.Exposure, error)
	ListOutcomes(ctx context.Context, appID, env string, eventNames []string, start, end time.Time) ([]domain.OutcomeEvent, error)
}

// Publisher emits experiment lifecycle events.
type Publisher interface {
	PublishExperimentConcluded(ctx context.Context, d event.ExperimentConcludedData) error
}

// IDGen issues unique experiment IDs.
type IDGen interface {
	Next() (string, error)
}

// Audit reuses the flags audit port for unified wake logging.
type Audit = appflags.Audit
type AuditEvent = appflags.AuditEvent
type Actor = appflags.Actor
