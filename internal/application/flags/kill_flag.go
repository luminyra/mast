package flags

import (
	"context"
	"fmt"

	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// KillFlag toggles the emergency kill switch on one flag and immediately
// publishes a new release without disturbing any pending draft.
func (s *Service) KillFlag(ctx context.Context, appID, env, flagKey string, killed bool, comment string, actor Actor) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	actor = actor.norm()
	var rel domain.Release
	err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		latest, ok, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return err
		}
		if !ok {
			return fault.NotFound("no release published yet")
		}
		doc, canon, sha, err := domain.ApplyKill(latest.Document, flagKey, killed)
		if err != nil {
			return err
		}
		if comment == "" {
			if killed {
				comment = fmt.Sprintf("kill flag %s", flagKey)
			} else {
				comment = fmt.Sprintf("restore flag %s", flagKey)
			}
		}
		rel = domain.Release{
			AppID:       appID,
			Env:         env,
			Version:     latest.Version + 1,
			Document:    doc,
			RawJSON:     canon,
			SHA256:      sha,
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
			Action:     "flag.killed",
			Resource:   "flag",
			ResourceID: flagKey,
			Outcome:    "success",
			Reason:     comment,
			Attrs:      map[string]any{"env": env, "flag_key": flagKey, "killed": killed, "version": rel.Version},
		}); err != nil {
			return err
		}
		if s.publisher != nil {
			if err := s.publisher.PublishFlagKilled(ctx, event.FlagKilledData{
				AppID:   appID,
				Env:     env,
				FlagKey: flagKey,
				Killed:  killed,
				Version: rel.Version,
				Actor:   actor.ID,
			}); err != nil {
				return err
			}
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
