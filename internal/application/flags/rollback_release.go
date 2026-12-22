package flags

import (
	"context"
	"fmt"

	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// RollbackRelease creates a new release whose document matches targetVersion.
func (s *Service) RollbackRelease(ctx context.Context, appID, env string, targetVersion int64, comment string, actor Actor) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	if targetVersion <= 0 {
		return domain.Release{}, fault.Invalid("target_version must be > 0", nil)
	}
	actor = actor.norm()
	var rel domain.Release
	err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		target, ok, err := s.store.GetRelease(ctx, appID, env, targetVersion)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound(fmt.Sprintf("release v%d not found", targetVersion))
		}
		latest, ok, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return err
		}
		var nextVersion int64 = 1
		if ok {
			nextVersion = latest.Version + 1
		}
		if comment == "" {
			comment = fmt.Sprintf("rollback to v%d", targetVersion)
		}
		rel = domain.Release{
			AppID:       appID,
			Env:         env,
			Version:     nextVersion,
			Document:    target.Document,
			RawJSON:     target.RawJSON,
			SHA256:      target.SHA256,
			Comment:     comment,
			PublishedBy: actor.ID,
			PublishedAt: s.now(),
		}
		if err := s.store.CreateRelease(ctx, rel); err != nil {
			return err
		}
		if err := s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			Action:     "flag.release.rollback",
			Resource:   "release",
			ResourceID: fmt.Sprintf("%s@v%d", env, rel.Version),
			Outcome:    "success",
			Reason:     comment,
			Attrs:      map[string]any{"env": env, "version": rel.Version, "target_version": targetVersion},
		}); err != nil {
			return err
		}
		if s.publisher != nil {
			return s.publisher.PublishRelease(ctx, event.ReleasePublishedData{
				AppID:       appID,
				Env:         env,
				Version:     rel.Version,
				SHA256:      rel.SHA256,
				Comment:     comment,
				PublishedBy: actor.ID,
			})
		}
		return nil
	})
	if err != nil {
		return domain.Release{}, err
	}
	s.hub.Notify(appID, env)
	return rel, nil
}
