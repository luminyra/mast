package flags

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// RollbackRelease is the command input for rolling back an environment to a
// prior release version.
type RollbackRelease struct {
	AppID         string
	Env           string
	TargetVersion int64
	Over          int64
	BaseVersion   int64
	Comment       string
	Actor         Actor
}

func (c RollbackRelease) envScope() (string, string) { return c.AppID, c.Env }

// Validate checks the environment name before opening a transaction.
func (c RollbackRelease) Validate() error { return domain.ValidateEnv(c.Env) }

type rollbackReleaseHandler struct{ s *Service }

func (h rollbackReleaseHandler) Handle(ctx context.Context, c RollbackRelease) (domain.Release, error) {
	return h.s.releaseInTx(ctx, c.AppID, c.Env, c.Over, c.Actor.norm(), func(ctx context.Context, v view, rel *domain.Release) (AuditEvent, error) {
		if c.BaseVersion != 0 && c.BaseVersion != v.Version {
			return AuditEvent{}, errReleased(v.Version)
		}
		if c.TargetVersion <= 0 {
			return AuditEvent{}, fault.Invalid("target_version must be > 0", nil)
		}
		target, ok, err := h.s.store.GetRelease(ctx, c.AppID, c.Env, c.TargetVersion)
		switch {
		case errors.Is(err, domain.ErrUnreadable):
			return AuditEvent{}, fault.Precondition(fmt.Sprintf("release v%d cannot be read by this mast, so nothing can be rolled back to it", c.TargetVersion))
		case err != nil:
			return AuditEvent{}, err
		case !ok:
			return AuditEvent{}, fault.NotFound(fmt.Sprintf("release v%d not found", c.TargetVersion))
		}
		if rel.Document, rel.RawJSON, rel.SHA256, err = h.s.keepKilled(ctx, v, target.Document); err != nil {
			return AuditEvent{}, err
		}
		rel.Comment = cmp.Or(c.Comment, fmt.Sprintf("rollback to v%d", c.TargetVersion))
		attrs := map[string]any{"env": c.Env, "version": rel.Version, "target_version": c.TargetVersion}
		if v.unreadable > 0 {
			attrs["unreadable_version"] = v.unreadable
		}
		return AuditEvent{Action: "flag.release.rollback", Resource: "release", ResourceID: releaseID(rel), Attrs: attrs}, nil
	})
}

// RollbackRelease creates a new release whose document is that of
// targetVersion, except that flags killed since stay killed. It is also the way
// past a latest release that cannot be read, which over has to name then: what
// that release changed is not in the new one, unless targetVersion had it. over
// is 0 otherwise. base is the latest release as the caller knows it, and a newer
// one a conflict; 0 replaces whichever is the latest.
func (s *Service) RollbackRelease(ctx context.Context, appID, env string, targetVersion, over, base int64, comment string, actor Actor) (domain.Release, error) {
	return s.commands().rollbackRelease.Handle(ctx, RollbackRelease{
		AppID:         appID,
		Env:           env,
		TargetVersion: targetVersion,
		Over:          over,
		BaseVersion:   base,
		Comment:       comment,
		Actor:         actor,
	})
}
