package flags

import (
	"context"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

const (
	maxPollWait     = 55 * time.Second
	defaultPollWait = 25 * time.Second
	dbSyncInterval  = 2 * time.Second
	// pollMargin is what is left of a caller's deadline to answer in.
	pollMargin = 500 * time.Millisecond
)

// PollRelease waits up to wait for a release newer than sinceVersion.
// One published by this replica is told at once; for those of the others it
// asks the database for the latest version every 2 seconds. Each time, and
// before it answers, it asks still, unless nil, whether the caller may have it,
// and ends with its error.
func (s *Service) PollRelease(ctx context.Context, appID, env string, sinceVersion int64, wait time.Duration, still func() error) (domain.Release, bool, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, false, err
	}
	select {
	case <-s.ending:
		// Told that nothing is new, a backend would ask again at once, and
		// again, for as long as the server takes to stop.
		return domain.Release{}, false, fault.Unavailable("mast is stopping")
	default:
	}
	if wait <= 0 {
		wait = defaultPollWait
	}
	if wait > maxPollWait {
		wait = maxPollWait
	}
	// A poll that ends with nothing new is an answer, not a timeout: it ends
	// before the call's deadline, which the server sets when the caller set
	// none and which may be shorter than wait.
	if deadline, ok := ctx.Deadline(); ok {
		wait = max(min(wait, time.Until(deadline)-pollMargin), 0)
	}

	// Subscribe BEFORE checking the store so we never miss a concurrent publish.
	ch, unsub := s.hub.Subscribe(appID, env)
	defer unsub()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	ticker := time.NewTicker(dbSyncInterval)
	defer ticker.Stop()

	for {
		if still != nil {
			if err := still(); err != nil {
				return domain.Release{}, false, err
			}
		}
		version, err := s.store.LatestVersion(ctx, appID, env)
		if err != nil {
			return domain.Release{}, false, err
		}
		if version > sinceVersion {
			l, err := s.latest(ctx, appID, env)
			return l.release, err == nil, err
		}
		select {
		case <-ctx.Done():
			return domain.Release{}, false, ctx.Err()
		case <-timer.C:
			return domain.Release{}, false, nil
		case <-s.ending:
			return domain.Release{}, false, nil
		case <-ch:
			// Again before looking, for the same reason.
			ch, unsub = s.hub.Subscribe(appID, env)
			defer unsub()
		case <-ticker.C:
		}
	}
}

// EndPolls has the polls that wait answer at once that nothing is new: a
// server that stops would wait for them otherwise. Those to come fail, and
// backends try again later.
func (s *Service) EndPolls(context.Context) error {
	s.endPolls.Do(func() { close(s.ending) })
	return nil
}

// ReportInstance records a backend replica's applied/rejected release heartbeat.
func (s *Service) ReportInstance(ctx context.Context, st domain.InstanceStatus) (domain.InstanceStatus, error) {
	if err := domain.ValidateEnv(st.Env); err != nil {
		return domain.InstanceStatus{}, err
	}
	if st.InstanceID == "" {
		return domain.InstanceStatus{}, fault.Invalid("instance_id is required", nil)
	}
	if len(st.InstanceID) > 1024 { // it is in an index
		return domain.InstanceStatus{}, fault.Invalid("instance_id must be at most 1024 bytes", nil)
	}
	st.LastSeenAt = s.now()
	if err := s.store.UpsertInstance(ctx, st); err != nil {
		return domain.InstanceStatus{}, err
	}
	return st, nil
}

// ExpireInstances deletes the instances that stopped reporting.
func (s *Service) ExpireInstances(ctx context.Context) error {
	return s.store.DeleteInstances(ctx, s.now().Add(-s.InstanceTTL))
}

// ListInstances returns the backend replicas of (appID, env) that still
// report.
func (s *Service) ListInstances(ctx context.Context, appID, env string) ([]domain.InstanceStatus, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return nil, err
	}
	return s.store.ListInstances(ctx, appID, env, s.now().Add(-s.InstanceTTL))
}
