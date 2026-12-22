package experiments

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/experiments"
)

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
