package experiments

import (
	"context"
	"reflect"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/domain/fault"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
)

// Create is the command input for registering a new experiment in draft state.
type Create struct {
	Experiment domain.Experiment
	Actor      Actor
}

// Validate checks environment and experiment invariants before opening a transaction.
func (c Create) Validate() error {
	if err := flagdomain.ValidateEnv(c.Experiment.Env); err != nil {
		return err
	}
	return c.Experiment.Validate()
}

type createHandler struct{ s *Service }

func (h createHandler) Handle(ctx context.Context, c Create) (domain.Experiment, error) {
	exp := c.Experiment
	now := h.s.now()
	if exp.ID == "" {
		id, err := h.s.ids.Next()
		if err != nil {
			return domain.Experiment{}, err
		}
		exp.ID = id
	}
	exp.State = domain.StateDraft
	exp.CreatedAt = now
	exp.UpdatedAt = now
	if err := h.s.store.CreateExperiment(ctx, exp); err != nil {
		return domain.Experiment{}, err
	}
	if err := h.s.recordAudit(ctx, AuditEvent{
		App:        exp.AppID,
		ActorKind:  actorKind(c.Actor),
		ActorID:    actorID(c.Actor),
		Action:     "experiment.created",
		Resource:   "experiment",
		ResourceID: exp.ID,
		Outcome:    "success",
		Attrs:      map[string]any{"env": exp.Env, "flag_key": exp.FlagKey, "name": exp.Name},
	}); err != nil {
		return domain.Experiment{}, err
	}
	return exp, nil
}

// Create registers a new experiment in draft state.
func (s *Service) Create(ctx context.Context, exp domain.Experiment, actor Actor) (domain.Experiment, error) {
	return s.commands().create.Handle(ctx, Create{Experiment: exp, Actor: actor})
}

// Start is the command input for starting a draft or paused experiment.
type Start struct {
	AppID string
	Env   string
	ID    string
	Actor Actor
}

type startHandler struct{ s *Service }

func (h startHandler) Handle(ctx context.Context, c Start) (domain.Experiment, error) {
	exp, ok, err := h.s.store.LockExperiment(ctx, c.AppID, c.Env, c.ID)
	if err != nil {
		return domain.Experiment{}, err
	}
	if !ok {
		return domain.Experiment{}, fault.NotFound("experiment not found")
	}
	if err := exp.Start(h.s.now()); err != nil {
		return domain.Experiment{}, err
	}
	if err := h.s.store.UpdateExperiment(ctx, exp); err != nil {
		return domain.Experiment{}, err
	}
	if err := h.s.recordAudit(ctx, AuditEvent{
		App:        c.AppID,
		ActorKind:  actorKind(c.Actor),
		ActorID:    actorID(c.Actor),
		Action:     "experiment.started",
		Resource:   "experiment",
		ResourceID: c.ID,
		Outcome:    "success",
		Attrs:      map[string]any{"env": c.Env, "flag_key": exp.FlagKey},
	}); err != nil {
		return domain.Experiment{}, err
	}
	return exp, nil
}

// Start starts a draft or paused experiment.
func (s *Service) Start(ctx context.Context, appID, env, id string, actor Actor) (domain.Experiment, error) {
	return s.commands().start.Handle(ctx, Start{AppID: appID, Env: env, ID: id, Actor: actor})
}

// Pause is the command input for pausing a running experiment.
type Pause struct {
	AppID string
	Env   string
	ID    string
	Actor Actor
}

type pauseHandler struct{ s *Service }

func (h pauseHandler) Handle(ctx context.Context, c Pause) (domain.Experiment, error) {
	exp, ok, err := h.s.store.LockExperiment(ctx, c.AppID, c.Env, c.ID)
	if err != nil {
		return domain.Experiment{}, err
	}
	if !ok {
		return domain.Experiment{}, fault.NotFound("experiment not found")
	}
	if err := exp.Pause(h.s.now()); err != nil {
		return domain.Experiment{}, err
	}
	if err := h.s.store.UpdateExperiment(ctx, exp); err != nil {
		return domain.Experiment{}, err
	}
	if err := h.s.recordAudit(ctx, AuditEvent{
		App:        c.AppID,
		ActorKind:  actorKind(c.Actor),
		ActorID:    actorID(c.Actor),
		Action:     "experiment.paused",
		Resource:   "experiment",
		ResourceID: c.ID,
		Outcome:    "success",
		Attrs:      map[string]any{"env": c.Env},
	}); err != nil {
		return domain.Experiment{}, err
	}
	return exp, nil
}

// Pause pauses a running experiment.
func (s *Service) Pause(ctx context.Context, appID, env, id string, actor Actor) (domain.Experiment, error) {
	return s.commands().pause.Handle(ctx, Pause{AppID: appID, Env: env, ID: id, Actor: actor})
}

// Conclude is the command input for concluding an experiment and persisting
// its final statistical results.
type Conclude struct {
	AppID          string
	Env            string
	ID             string
	WinningVariant string
	Conclusion     string
	Actor          Actor
}

type concludeHandler struct{ s *Service }

func (h concludeHandler) Handle(ctx context.Context, c Conclude) (domain.Experiment, error) {
	for try := 1; ; try++ {
		exp, changed, err := h.s.conclude(ctx, c.AppID, c.Env, c.ID, c.WinningVariant, c.Conclusion, c.Actor)
		if !changed {
			return exp, err
		}
		if try == 3 {
			return domain.Experiment{}, fault.Conflict("the experiment was changed meanwhile")
		}
	}
}

// Conclude marks an experiment concluded, saves its results for good and emits an integration event.
func (s *Service) Conclude(ctx context.Context, appID, env, id, winningVariant, conclusion string, actor Actor) (domain.Experiment, error) {
	return s.commands().conclude.Handle(ctx, Conclude{
		AppID:          appID,
		Env:            env,
		ID:             id,
		WinningVariant: winningVariant,
		Conclusion:     conclusion,
		Actor:          actor,
	})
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
