package events

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RollUp is the command input for bringing the hourly or daily rollup series
// up to date.
type RollUp struct {
	Granularity domain.Granularity
}

type rollUpHandler struct{ s *Service }

func (h rollUpHandler) Handle(ctx context.Context, c RollUp) (struct{}, error) {
	_, err := h.s.store.RollUp(ctx, c.Granularity, h.s.now())
	return struct{}{}, err
}

// RollUp brings the hourly or daily series up to date.
func (s *Service) RollUp(ctx context.Context, g domain.Granularity) error {
	_, err := s.commands().rollUp.Handle(ctx, RollUp{Granularity: g})
	return err
}
