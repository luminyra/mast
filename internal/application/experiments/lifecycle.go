package experiments

import (
	"context"
	"reflect"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/domain/fault"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
)

// Create registers a new experiment in draft state.
func (s *Service) Create(ctx context.Context, exp domain.Experiment, actor Actor) (domain.Experiment, error) {
	if err := flagdomain.ValidateEnv(exp.Env); err != nil {
		return domain.Experiment{}, err
	}
	now := s.now()
	if exp.ID == "" {
		id, err := s.ids.Next()
		if err != nil {
			return domain.Experiment{}, err
		}
		exp.ID = id
	}
	exp.State = domain.StateDraft
	exp.CreatedAt = now
	exp.UpdatedAt = now
	if err := exp.Validate(); err != nil {
		return domain.Experiment{}, err
	}
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		if err := s.store.CreateExperiment(ctx, exp); err != nil {
			return err
		}
		return s.recordAudit(ctx, AuditEvent{
			App:        exp.AppID,
			ActorKind:  actorKind(actor),
			ActorID:    actorID(actor),
			Action:     "experiment.created",
			Resource:   "experiment",
			ResourceID: exp.ID,
			Outcome:    "success",
			Attrs:      map[string]any{"env": exp.Env, "flag_key": exp.FlagKey, "name": exp.Name},
		})
	})
	return exp, err
}

// Get returns one experiment by ID.
func (s *Service) Get(ctx context.Context, appID, env, id string) (domain.Experiment, error) {
	exp, ok, err := s.store.GetExperiment(ctx, appID, env, id)
	if err != nil {
		return domain.Experiment{}, err
	}
	if !ok {
		return domain.Experiment{}, fault.NotFound("experiment not found")
	}
	return exp, nil
}

// List returns all experiments for (appID, env).
func (s *Service) List(ctx context.Context, appID, env string) ([]domain.Experiment, error) {
	return s.store.ListExperiments(ctx, appID, env)
}

// Start starts a draft or paused experiment.
func (s *Service) Start(ctx context.Context, appID, env, id string, actor Actor) (domain.Experiment, error) {
	var exp domain.Experiment
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		var ok bool
		var err error
		exp, ok, err = s.store.LockExperiment(ctx, appID, env, id)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound("experiment not found")
		}
		if err := exp.Start(s.now()); err != nil {
			return err
		}
		if err := s.store.UpdateExperiment(ctx, exp); err != nil {
			return err
		}
		return s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actorKind(actor),
			ActorID:    actorID(actor),
			Action:     "experiment.started",
			Resource:   "experiment",
			ResourceID: id,
			Outcome:    "success",
			Attrs:      map[string]any{"env": env, "flag_key": exp.FlagKey},
		})
	})
	return exp, err
}

// Pause pauses a running experiment.
func (s *Service) Pause(ctx context.Context, appID, env, id string, actor Actor) (domain.Experiment, error) {
	var exp domain.Experiment
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		var ok bool
		var err error
		exp, ok, err = s.store.LockExperiment(ctx, appID, env, id)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound("experiment not found")
		}
		if err := exp.Pause(s.now()); err != nil {
			return err
		}
		if err := s.store.UpdateExperiment(ctx, exp); err != nil {
			return err
		}
		return s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actorKind(actor),
			ActorID:    actorID(actor),
			Action:     "experiment.paused",
			Resource:   "experiment",
			ResourceID: id,
			Outcome:    "success",
			Attrs:      map[string]any{"env": env},
		})
	})
	return exp, err
}

// Conclude marks an experiment concluded, saves its results for good and emits an integration event.
func (s *Service) Conclude(ctx context.Context, appID, env, id, winningVariant, conclusion string, actor Actor) (domain.Experiment, error) {
	for try := 1; ; try++ {
		exp, changed, err := s.conclude(ctx, appID, env, id, winningVariant, conclusion, actor)
		if !changed {
			return exp, err
		}
		if try == 3 {
			return domain.Experiment{}, fault.Conflict("the experiment was changed meanwhile")
		}
	}
}

// conclude is Conclude unless somebody changes the experiment while its
// results are worked out. That is done before the transaction, for it takes a
// snapshot of the events, on which nothing can be written.
func (s *Service) conclude(ctx context.Context, appID, env, id, winningVariant, conclusion string, actor Actor) (exp domain.Experiment, changed bool, err error) {
	was, err := s.Get(ctx, appID, env, id)
	if err != nil {
		return domain.Experiment{}, false, err
	}
	now := s.now()
	exp = was
	if err := exp.Conclude(winningVariant, conclusion, now); err != nil {
		return exp, false, err
	}
	// The events this is worked out from are archived from now on.
	res, err := s.compute(ctx, exp)
	if err != nil {
		return exp, false, err
	}
	err = s.store.Tx(ctx, func(ctx context.Context) error {
		held, ok, err := s.store.LockExperiment(ctx, appID, env, id)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound("experiment not found")
		}
		if changed = !reflect.DeepEqual(held, was); changed {
			return nil
		}
		if err := s.store.SaveResults(ctx, appID, env, res); err != nil {
			return err
		}
		if err := s.store.UpdateExperiment(ctx, exp); err != nil {
			return err
		}
		if err := s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actorKind(actor),
			ActorID:    actorID(actor),
			Action:     "experiment.concluded",
			Resource:   "experiment",
			ResourceID: id,
			Outcome:    "success",
			Reason:     conclusion,
			Attrs:      map[string]any{"env": env, "winning_variant": winningVariant},
		}); err != nil {
			return err
		}
		if s.publisher != nil {
			return s.publisher.PublishExperimentConcluded(ctx, event.ExperimentConcludedData{
				AppID:          appID,
				Env:            env,
				ExperimentID:   id,
				FlagKey:        exp.FlagKey,
				WinningVariant: winningVariant,
				Conclusion:     conclusion,
			})
		}
		return nil
	})
	return exp, changed, err
}

func actorKind(a Actor) string {
	if a.Kind == "" {
		return "service"
	}
	return a.Kind
}

func actorID(a Actor) string {
	if a.ID == "" {
		return "system"
	}
	return a.ID
}
