package events

import (
	"context"
	"slices"
	"strings"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// ListSchemas returns every registered schema for appID.
func (s *Service) ListSchemas(ctx context.Context, appID string) ([]domain.Schema, error) {
	return s.store.ListSchemas(ctx, appID)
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

// UserRecords returns what is stored of the users among subjects, or of all of
// the app's users when there are none. Visitors and deleted users are none.
func (s *Service) UserRecords(ctx context.Context, appID string, subjects []string) ([]SubjectRecord, error) {
	records, err := s.store.SubjectRecords(ctx, appID, subjects)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(records, func(r SubjectRecord) bool { return !isUser(r.ID) }), nil
}

// ErasureStatus returns the erasures of an app that are under way, by stage.
func (s *Service) ErasureStatus(ctx context.Context, appID string) ([]ErasureCount, error) {
	return s.store.ErasureStatus(ctx, appID)
}

// Erased returns those of subjects that stand for deleted users, or for their
// visitors when they start with anon:.
func (s *Service) Erased(ctx context.Context, appID string, subjects []string) (map[string]bool, error) {
	var anonymous []string
	for _, id := range subjects {
		if a, ok := strings.CutPrefix(id, domain.AnonymousPrefix); ok {
			anonymous = append(anonymous, a)
		}
	}
	users, visitors, err := s.store.ErasedIdentities(ctx, appID, subjects, anonymous)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(users)+len(visitors))
	for id := range users {
		out[id] = true
	}
	for id := range visitors {
		out[domain.AnonymousPrefix+id] = true
	}
	return out, nil
}
