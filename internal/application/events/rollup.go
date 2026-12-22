package events

import (
	"context"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RollUp brings the hourly or daily series up to date.
func (s *Service) RollUp(ctx context.Context, g domain.Granularity) error {
	_, err := s.store.RollUp(ctx, g, s.now())
	return err
}

// QueryMetricSeries returns time-series points from pre-aggregated rollups.
func (s *Service) QueryMetricSeries(ctx context.Context, appID, env, eventName, granularity string, start, end time.Time) ([]domain.MetricPoint, error) {
	g, err := domain.ParseGranularity(granularity)
	if err != nil {
		return nil, err
	}
	if end.IsZero() {
		end = s.now()
	}
	if start.IsZero() {
		if g == domain.GranularityDay {
			start = end.Add(-30 * 24 * time.Hour)
		} else {
			start = end.Add(-24 * time.Hour)
		}
	}
	return s.store.QueryMetricSeries(ctx, appID, env, eventName, g, start, end)
}

// ListRecentEvents returns recent stored events for live inspection.
func (s *Service) ListRecentEvents(ctx context.Context, appID, env, name, subjectID string, limit int) ([]domain.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.store.ListRecentEvents(ctx, appID, env, name, subjectID, limit)
}

// ListIngestErrors returns recent schema/validation failures for governance debugging.
func (s *Service) ListIngestErrors(ctx context.Context, appID string, limit int) ([]domain.IngestError, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.store.ListIngestErrors(ctx, appID, limit)
}
