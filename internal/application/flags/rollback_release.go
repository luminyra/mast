package flags

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// RollbackRelease creates a new release whose document is that of
// targetVersion, except that flags killed since stay killed. It is also the way
// past a latest release that cannot be read, which over has to name then: what
// that release changed is not in the new one, unless targetVersion had it. over
// is 0 otherwise.
func (s *Service) RollbackRelease(ctx context.Context, appID, env string, targetVersion, over int64, comment string, actor Actor) (domain.Release, error) {
	return s.release(ctx, appID, env, over, actor.norm(), func(ctx context.Context, v view, rel *domain.Release) (AuditEvent, error) {
		if targetVersion <= 0 {
			return AuditEvent{}, fault.Invalid("target_version must be > 0", nil)
		}
		target, ok, err := s.store.GetRelease(ctx, appID, env, targetVersion)
		switch {
		case errors.Is(err, domain.ErrUnreadable):
			return AuditEvent{}, fault.Precondition(fmt.Sprintf("release v%d cannot be read by this mast, so nothing can be rolled back to it", targetVersion))
		case err != nil:
			return AuditEvent{}, err
		case !ok:
			return AuditEvent{}, fault.NotFound(fmt.Sprintf("release v%d not found", targetVersion))
		}
		if rel.Document, rel.RawJSON, rel.SHA256, err = s.keepKilled(ctx, v, target.Document); err != nil {
			return AuditEvent{}, err
		}
		rel.Comment = cmp.Or(comment, fmt.Sprintf("rollback to v%d", targetVersion))
		attrs := map[string]any{"env": env, "version": rel.Version, "target_version": targetVersion}
		if v.unreadable > 0 {
			attrs["unreadable_version"] = v.unreadable
		}
		return AuditEvent{Action: "flag.release.rollback", Resource: "release", ResourceID: releaseID(rel), Attrs: attrs}, nil
	})
}
