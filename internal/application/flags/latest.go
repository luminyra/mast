package flags

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// live is a release ready to evaluate.
type live struct {
	release domain.Release
	flags   *vane.Flags
}

// latest returns the latest release, compiled: the one in memory when it
// still is the latest.
func (s *Service) latest(ctx context.Context, appID, env string) (live, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return live{}, err
	}
	key := hubKey(appID, env)
	last, known := s.known(key)
	version, err := s.store.LatestVersion(ctx, appID, env)
	if err != nil {
		// An environment without a release may be any name a client sent, so
		// that only those of which there was one are kept in mind.
		if known && !errors.Is(err, context.Canceled) {
			s.fell(ctx, appID, env, last.release.Version, 0, err)
		}
		return live{}, err
	}
	if known && last.release.Version == version {
		s.caughtUp(ctx, appID, env)
		return last, nil
	}
	var l live
	if l.release, err = s.GetRelease(ctx, appID, env, version); err == nil {
		l.flags, err = vane.New(l.release.Document, vane.Options{})
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return live{}, err
		}
		unreadable := version
		if ctx.Err() != nil {
			unreadable = 0 // It took too long, which says nothing of the release.
		}
		if known || unreadable > 0 {
			s.fell(ctx, appID, env, last.release.Version, unreadable, err)
		}
		return live{}, fmt.Errorf("release %d of %s: %w", version, env, err)
	}
	if version > 0 {
		s.mu.Lock()
		s.live[key] = l
		s.mu.Unlock()
	}
	s.caughtUp(ctx, appID, env)
	return l, nil
}

func (s *Service) known(key string) (live, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.live[key]
	return l, ok
}

const (
	// askLatest is how long serving waits for the database while it has a
	// release to go on with, and retryLatest how long it then goes on without
	// asking: a database that hangs would hold up every request.
	askLatest   = 2 * time.Second
	retryLatest = 2 * time.Second
	// tellStale is how often the log tells of a release that is not served.
	tellStale = time.Minute
)

// Stale is an environment whose latest release is not served.
type Stale struct {
	App, Env string
	Since    time.Time
	// InUse is the release that is served instead, 0 without any.
	InUse int64
	// Unreadable is the release that the database has and that cannot be read,
	// 0 when the database did not say which is the latest.
	Unreadable int64
}

type stale struct {
	Stale
	retry, told time.Time
}

// serving returns the release to evaluate flags with: the latest or, while that
// cannot be had, the one that this replica used last. An environment that it has
// not served before is an error then: without a release, all flags would look as
// if there were none.
func (s *Service) serving(ctx context.Context, appID, env string) (live, error) {
	key := hubKey(appID, env)
	last, ok := s.known(key)
	if !ok {
		return s.latest(ctx, appID, env)
	}
	// While it is known to fail, one request at a time finds out whether it
	// still does.
	s.mu.Lock()
	if x := s.stale[key]; x != nil {
		if now := s.now(); now.Before(x.retry) {
			s.mu.Unlock()
			return last, nil
		}
		x.retry = s.now().Add(askLatest + retryLatest)
	}
	s.mu.Unlock()
	ask, cancel := context.WithTimeout(ctx, askLatest)
	defer cancel()
	l, err := s.latest(ask, appID, env)
	if err == nil || ctx.Err() != nil {
		return l, err
	}
	return last, nil
}

// fell notes that the latest release of an environment cannot be served, and
// logs it now and then.
func (s *Service) fell(ctx context.Context, appID, env string, inUse, unreadable int64, err error) {
	key, now := hubKey(appID, env), s.now()
	s.mu.Lock()
	x := s.stale[key]
	if x == nil {
		x = &stale{App: appID, Env: env, Since: now}
		s.stale[key] = x
	}
	tell := now.Sub(x.told) >= tellStale || x.Unreadable != unreadable
	if tell {
		x.told = now
	}
	x.InUse, x.Unreadable, x.retry = inUse, unreadable, now.Add(retryLatest)
	s.mu.Unlock()
	if !tell {
		return
	}
	log := s.logger().With(slog.String("app", appID), slog.String("env", env), slog.Int64("in_use", inUse), slog.Any("error", err))
	if unreadable > 0 {
		log.ErrorContext(ctx, "the latest release cannot be read; flags are answered with the one before, and without one not at all", slog.Int64("version", unreadable))
		return
	}
	log.WarnContext(ctx, "the database does not say which release is the latest; flags are answered with the one in memory")
}

func (s *Service) logger() *slog.Logger { return cmp.Or(s.Logger, slog.Default()) }

func (s *Service) caughtUp(ctx context.Context, appID, env string) {
	key := hubKey(appID, env)
	s.mu.RLock()
	x := s.stale[key]
	s.mu.RUnlock()
	if x == nil {
		return
	}
	s.mu.Lock()
	delete(s.stale, key)
	s.mu.Unlock()
	s.logger().InfoContext(ctx, "the latest release is served again", slog.String("app", appID), slog.String("env", env))
}

// Stale returns the environments whose latest release this replica does not
// serve, of one app or, without an ID, of all.
func (s *Service) Stale(appID string) []Stale {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Stale
	for _, x := range s.stale {
		if appID == "" || x.App == appID {
			out = append(out, x.Stale)
		}
	}
	slices.SortFunc(out, func(a, b Stale) int { return cmp.Or(cmp.Compare(a.App, b.App), cmp.Compare(a.Env, b.Env)) })
	return out
}

// CatchUp tries again to read what Stale lists until ctx ends, also what nobody
// asks for: what it tells must end once it is over.
func (s *Service) CatchUp(ctx context.Context) error {
	tick := time.NewTicker(retryLatest)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		for _, x := range s.Stale("") {
			ask, cancel := context.WithTimeout(ctx, askLatest)
			_, err := s.latest(ask, x.App, x.Env)
			late := ask.Err() != nil
			cancel()
			if err != nil && late {
				break // The others would take as long.
			}
		}
	}
}
