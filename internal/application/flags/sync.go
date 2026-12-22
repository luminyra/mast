package flags

import (
	"context"
	"time"

	domain "github.com/luminyra/mast/internal/domain/flags"
)

const (
	maxPollWait     = 55 * time.Second
	defaultPollWait = 25 * time.Second
	dbSyncInterval  = 2 * time.Second
)

// PollRelease waits up to wait for a release newer than sinceVersion.
// Across multiple mast replicas sharing one PostgreSQL database, it also
// checks the database every 2 seconds in addition to immediate in-process wakeups.
func (s *Service) PollRelease(ctx context.Context, appID, env string, sinceVersion int64, wait time.Duration) (domain.Release, bool, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, false, err
	}
	if wait <= 0 {
		wait = defaultPollWait
	}
	if wait > maxPollWait {
		wait = maxPollWait
	}

	// Subscribe BEFORE checking the store so we never miss a concurrent publish.
	ch, unsub := s.hub.Subscribe(appID, env)
	defer unsub()

	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return domain.Release{}, false, err
	}
	if rel.Version > sinceVersion {
		return rel, true, nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()
	ticker := time.NewTicker(dbSyncInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return domain.Release{}, false, ctx.Err()
		case <-timer.C:
			return domain.Release{}, false, nil
		case <-ch:
			rel, err := s.GetRelease(ctx, appID, env, 0)
			if err != nil {
				return domain.Release{}, false, err
			}
			if rel.Version > sinceVersion {
				return rel, true, nil
			}
			ch, unsub = s.hub.Subscribe(appID, env)
			defer unsub()
		case <-ticker.C:
			rel, err := s.GetRelease(ctx, appID, env, 0)
			if err != nil {
				return domain.Release{}, false, err
			}
			if rel.Version > sinceVersion {
				return rel, true, nil
			}
		}
	}
}

// ReportInstance records a backend replica's applied/rejected release heartbeat.
func (s *Service) ReportInstance(ctx context.Context, st domain.InstanceStatus) (domain.InstanceStatus, error) {
	if err := domain.ValidateEnv(st.Env); err != nil {
		return domain.InstanceStatus{}, err
	}
	if st.InstanceID == "" {
		return domain.InstanceStatus{}, domain.ErrInvalid("instance_id is required", nil)
	}
	st.LastSeenAt = s.now()
	if err := s.store.UpsertInstance(ctx, st); err != nil {
		return domain.InstanceStatus{}, err
	}
	return st, nil
}

// ListInstances returns connected backend replicas for (appID, env).
func (s *Service) ListInstances(ctx context.Context, appID, env string) ([]domain.InstanceStatus, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, err
	}
	return s.store.ListInstances(ctx, appID, env)
}
