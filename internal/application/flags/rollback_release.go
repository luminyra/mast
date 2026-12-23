package flags

import (
	"cmp"
	"context"
	"fmt"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// RollbackRelease creates a new release whose document is that of
// targetVersion, except that flags killed since stay killed.
func (s *Service) RollbackRelease(ctx context.Context, appID, env string, targetVersion int64, comment string, actor Actor) (domain.Release, error) {
	return s.release(ctx, appID, env, actor.norm(), func(ctx context.Context, latest domain.Release, rel *domain.Release) (AuditEvent, error) {
		if targetVersion <= 0 {
			return AuditEvent{}, fault.Invalid("target_version must be > 0", nil)
		}
		target, ok, err := s.store.GetRelease(ctx, appID, env, targetVersion)
		if err != nil {
			return AuditEvent{}, err
		}
		if !ok {
			return AuditEvent{}, fault.NotFound(fmt.Sprintf("release v%d not found", targetVersion))
		}
		if rel.Document, rel.RawJSON, rel.SHA256, err = s.keepKilled(ctx, latest, appID, env, target.Document); err != nil {
			return AuditEvent{}, err
		}
		rel.Comment = cmp.Or(comment, fmt.Sprintf("rollback to v%d", targetVersion))
		return AuditEvent{
			Action:     "flag.release.rollback",
			Resource:   "release",
			ResourceID: releaseID(rel),
			Attrs:      map[string]any{"env": env, "version": rel.Version, "target_version": targetVersion},
		}, nil
	})
}
