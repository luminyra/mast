package events

import (
	"context"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RollupMetrics aggregates raw events in [from, to) into hourly and daily rollup tables.
func (s *Service) RollupMetrics(ctx context.Context, from, to time.Time) (int64, error) {
	if to.IsZero() {
		to = s.now()
	}
	if from.IsZero() {
		from = to.Add(-2 * time.Hour)
	}
	return s.store.RollupRange(ctx, from, to)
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
