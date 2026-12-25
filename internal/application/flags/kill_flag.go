package flags

import (
	"cmp"
	"context"
	"fmt"

	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// KillFlag toggles the emergency kill switch on one flag and immediately
// publishes a new release without disturbing any pending draft. The rest of
// the flag stays as the latest release has it, so once restored it serves by
// the rules that are live then, which a rollback may have changed. Nothing
// else takes a kill switch back.
//
// While the latest release cannot be read there is nothing to publish anew. A
// kill is then noted beside it and holds with the release that is served, which
// is returned; the next release has it.
func (s *Service) KillFlag(ctx context.Context, appID, env, flagKey string, killed bool, comment string, actor Actor) (domain.Release, error) {
	actor = actor.norm()
	var rel domain.Release
	err := s.change(ctx, appID, env, func(ctx context.Context, v view) (err error) {
		if v.unreadable == 0 {
			rel, err = s.releaseAfter(ctx, v, actor, func(ctx context.Context, v view, rel *domain.Release) (AuditEvent, error) {
				return s.kill(ctx, v, rel, flagKey, killed, comment, actor)
			})
			return err
		}
		if !killed {
			return v.errUnreadable("no flag can be restored")
		}
		rel, err = s.noteKill(ctx, v, flagKey, comment, actor)
		return err
	})
	return rel, err
}

func (s *Service) kill(ctx context.Context, v view, rel *domain.Release, flagKey string, killed bool, comment string, actor Actor) (AuditEvent, error) {
	if v.Version == 0 {
		return AuditEvent{}, fault.NotFound("no release published yet")
	}
	var err error
	if rel.Document, rel.RawJSON, rel.SHA256, err = domain.ApplyKill(v.release.Document, flagKey, killed); err != nil {
		return AuditEvent{}, err
	}
	verb := "restore"
	if killed {
		verb = "kill"
	}
	rel.Comment = cmp.Or(comment, verb+" flag "+flagKey)
	if err := s.tellKilled(ctx, v, flagKey, killed, rel.Version, actor); err != nil {
		return AuditEvent{}, err
	}
	return AuditEvent{
		Action:     "flag.killed",
		Resource:   "flag",
		ResourceID: flagKey,
		Attrs:      map[string]any{"env": rel.Env, "flag_key": flagKey, "killed": killed, "version": rel.Version},
	}, nil
}

// noteKill kills a flag without a release.
func (s *Service) noteKill(ctx context.Context, v view, flagKey, comment string, actor Actor) (domain.Release, error) {
	appID, env := v.release.AppID, v.release.Env
	if flagKey == "" {
		return domain.Release{}, fault.Invalid("flag_key is required", nil)
	}
	if _, ok := v.release.Document.Flags[flagKey]; !ok {
		// Only the release that cannot be read may have it, and backends that can.
		in, err := s.store.ReleasedFlags(ctx, appID, env, v.unreadable)
		if err != nil {
			return domain.Release{}, err
		}
		if _, ok := in[flagKey]; !ok {
			return domain.Release{}, fault.NotFound(fmt.Sprintf("flag %q not found", flagKey))
		}
	}
	if err := s.store.AddKill(ctx, Kill{AppID: appID, Env: env, Flag: flagKey, Comment: comment, By: actor.ID, At: s.now()}); err != nil {
		return domain.Release{}, err
	}
	if err := s.tellKilled(ctx, v, flagKey, true, 0, actor); err != nil {
		return domain.Release{}, err
	}
	if err := s.recordAudit(ctx, AuditEvent{
		App: appID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: "flag.killed", Resource: "flag", ResourceID: flagKey, Outcome: "success", Reason: cmp.Or(comment, "kill flag "+flagKey),
		Attrs: map[string]any{"env": env, "flag_key": flagKey, "killed": true, "unreadable_version": v.unreadable},
	}); err != nil {
		return domain.Release{}, err
	}
	v, err := s.read(ctx, appID, env)
	return v.release, err
}

func (s *Service) tellKilled(ctx context.Context, v view, flagKey string, killed bool, version int64, actor Actor) error {
	if s.publisher == nil {
		return nil
	}
	return s.publisher.PublishFlagKilled(ctx, event.FlagKilledData{
		AppID:   v.release.AppID,
		Env:     v.release.Env,
		FlagKey: flagKey,
		Killed:  killed,
		Version: version,
		Actor:   actor.ID,
	})
}
