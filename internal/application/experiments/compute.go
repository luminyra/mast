package experiments

import (
	"context"
	"slices"

	domain "github.com/luminyra/mast/internal/domain/experiments"
)

// compute works out exp's exposure-attributed statistics as of now.
func (s *Service) compute(ctx context.Context, exp domain.Experiment) (domain.Results, error) {
	if s.reader == nil {
		return domain.Evaluate(exp, nil, nil, s.now()), nil
	}

	eventNames := []string{exp.PrimaryMetric.EventName}
	for _, gm := range exp.GuardrailMetrics {
		if !slices.Contains(eventNames, gm.EventName) {
			eventNames = append(eventNames, gm.EventName)
		}
	}
	// Both as of one moment: a user deleted between the two would be one
	// person in the first and another in the second.
	var exposures []domain.Exposure
	var outcomes []domain.OutcomeEvent
	if err := s.reader.Snapshot(ctx, func(ctx context.Context) (err error) {
		if exposures, err = s.reader.ListExposures(ctx, exp.AppID, exp.Env, exp.FlagKey, exp.StartedAt, exp.EndedAt); err != nil {
			return err
		}
		outcomes, err = s.reader.ListOutcomes(ctx, exp.AppID, exp.Env, eventNames, exp.StartedAt, exp.EndedAt)
		return err
	}); err != nil {
		return domain.Results{}, err
	}

	return domain.Evaluate(exp, exposures, outcomes, s.now()), nil
}
