package experiments

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/domain/fault"
)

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

// GetResults computes the results of an experiment as of now, or returns the
// ones it was concluded with.
func (s *Service) GetResults(ctx context.Context, appID, env, id string) (domain.Results, error) {
	exp, err := s.Get(ctx, appID, env, id)
	if err != nil {
		return domain.Results{}, err
	}
	if exp.State == domain.StateConcluded {
		if res, ok, err := s.store.GetResults(ctx, appID, env, id); err != nil || ok {
			return res, err
		}
	}
	return s.compute(ctx, exp)
}
