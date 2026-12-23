package flags

import (
	"cmp"
	"context"

	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// KillFlag toggles the emergency kill switch on one flag and immediately
// publishes a new release without disturbing any pending draft. The rest of
// the flag stays as the latest release has it, so once restored it serves by
// the rules that are live then, which a rollback may have changed. Nothing
// else takes a kill switch back.
func (s *Service) KillFlag(ctx context.Context, appID, env, flagKey string, killed bool, comment string, actor Actor) (domain.Release, error) {
	actor = actor.norm()
	return s.release(ctx, appID, env, actor, func(ctx context.Context, latest domain.Release, rel *domain.Release) (AuditEvent, error) {
		if latest.Version == 0 {
			return AuditEvent{}, fault.NotFound("no release published yet")
		}
		var err error
		if rel.Document, rel.RawJSON, rel.SHA256, err = domain.ApplyKill(latest.Document, flagKey, killed); err != nil {
			return AuditEvent{}, err
		}
		verb := "restore"
		if killed {
			verb = "kill"
		}
		rel.Comment = cmp.Or(comment, verb+" flag "+flagKey)
		if s.publisher != nil {
			if err := s.publisher.PublishFlagKilled(ctx, event.FlagKilledData{
				AppID:   appID,
				Env:     env,
				FlagKey: flagKey,
				Killed:  killed,
				Version: rel.Version,
				Actor:   actor.ID,
			}); err != nil {
				return AuditEvent{}, err
			}
		}
		return AuditEvent{
			Action:     "flag.killed",
			Resource:   "flag",
			ResourceID: flagKey,
			Attrs:      map[string]any{"env": env, "flag_key": flagKey, "killed": killed, "version": rel.Version},
		}, nil
	})
}
