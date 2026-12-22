package experiments

import (
	"context"
	"slices"

	domain "github.com/luminyra/mast/internal/domain/experiments"
)

// ComputeResults recomputes exposure-attributed statistics for one experiment
// and saves the snapshot.
func (s *Service) ComputeResults(ctx context.Context, appID, env, id string) (domain.Results, error) {
	exp, err := s.Get(ctx, appID, env, id)
	if err != nil {
		return domain.Results{}, err
	}
	if s.reader == nil {
		return domain.Evaluate(exp, nil, nil, s.now()), nil
	}

	exposures, err := s.reader.ListExposures(ctx, appID, env, exp.FlagKey, exp.StartedAt, exp.EndedAt)
	if err != nil {
		return domain.Results{}, err
	}
	eventNames := []string{exp.PrimaryMetric.EventName}
	for _, gm := range exp.GuardrailMetrics {
		if !slices.Contains(eventNames, gm.EventName) {
			eventNames = append(eventNames, gm.EventName)
		}
	}
	outcomes, err := s.reader.ListOutcomes(ctx, appID, env, eventNames, exp.StartedAt, exp.EndedAt)
	if err != nil {
		return domain.Results{}, err
	}

	res := domain.Evaluate(exp, exposures, outcomes, s.now())
	if err := s.store.SaveResults(ctx, appID, env, res); err != nil {
		return domain.Results{}, err
	}
	return res, nil
}
