package flags

import (
	"context"
	"slices"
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

// Poll is a backend's wait for a release.
type Poll struct {
	// Since is the version that it has.
	Since int64
	// Killed are the flags that it has as killed.
	Killed []string
	// TakesKills says that it knows what Polled.Killed is. Told that by an answer
	// that comes at once, one that does not would ask again at once, forever.
	TakesKills bool
	// Wait is how long it waits, 25 seconds when it is not positive.
	Wait time.Duration
	// Allowed reports whether the app is on, or an error when the caller may
	// not have releases any more. It is asked each time before the database is.
	// Nil is a caller to whom neither happens.
	Allowed func() (on bool, err error)
}

// Polled is what a Poll came to.
type Polled struct {
	// Release is newer than Since when Changed is set.
	Release domain.Release
	Changed bool
	// Off says that the app is turned off.
	Off bool
	// Killed names all killed flags when the backend lacks one that no Release
	// tells it of: the app is off, or the kill is in none.
	Killed []string
}

// PollRelease waits for a release newer than the one a backend has. One
// published by this replica is told at once; for those of the others it asks the
// database for the latest version every 2 seconds. Of an app that is turned off
// it tells only which flags are killed, and so it does of flags that were killed
// while the latest release could not be read.
func (s *Service) PollRelease(ctx context.Context, appID, env string, p Poll) (Polled, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return Polled{}, err
	}
	select {
	case <-s.ending:
		// Told that nothing is new, a backend would ask again at once, and
		// again, for as long as the server takes to stop.
		return Polled{}, fault.Unavailable("mast is stopping")
	default:
	}
	wait := p.Wait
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
		on := true
		if p.Allowed != nil {
			var err error
			if on, err = p.Allowed(); err != nil {
				return Polled{}, err
			}
		}
		v, err := s.latest(ctx, appID, env, false)
		if err != nil {
			return Polled{}, err
		}
		newer := v.release.Version > p.Since
		if on && newer {
			return Polled{Release: v.release, Changed: true}, nil
		}
		// Who has the release in use has what it kills, but not what was killed
		// beside it.
		killed := v.beside()
		if newer {
			killed = v.killed
		}
		if p.TakesKills && slices.ContainsFunc(killed, func(key string) bool { return !slices.Contains(p.Killed, key) }) {
			return Polled{Off: !on, Killed: killed}, nil
		}
		select {
		case <-ctx.Done():
			return Polled{}, ctx.Err()
		case <-timer.C:
			return Polled{Off: !on}, nil
		case <-s.ending:
			return Polled{Off: !on}, nil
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
