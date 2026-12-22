package experiments

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/experiments"
)

// GetResults computes live results for running/paused experiments or returns
// the finalized results for concluded experiments.
func (s *Service) GetResults(ctx context.Context, appID, env, id string) (domain.Results, error) {
	exp, err := s.Get(ctx, appID, env, id)
	if err != nil {
		return domain.Results{}, err
	}
	if exp.State == domain.StateConcluded {
		if cached, ok, err := s.store.GetResults(ctx, appID, env, id); err == nil && ok {
			return cached, nil
		}
	}
	return s.ComputeResults(ctx, appID, env, id)
}
