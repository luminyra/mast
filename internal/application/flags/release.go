package flags

import (
	"context"
	"fmt"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// release makes the next release of an environment, audits it and tells of
// it. compose fills in its document and comment, given the latest release,
// the zero Release before the first, and returns the action to audit.
func (s *Service) release(ctx context.Context, appID, env string, actor Actor, compose func(ctx context.Context, latest domain.Release, rel *domain.Release) (AuditEvent, error)) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	var rel domain.Release
	err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		latest, _, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return err
		}
		rel = domain.Release{AppID: appID, Env: env, Version: latest.Version + 1, PublishedBy: actor.ID, PublishedAt: s.now()}
		audited, err := compose(ctx, latest, &rel)
		if err != nil {
			return err
		}
		if err := s.store.CreateRelease(ctx, rel); err != nil {
			return err
		}
		killed := domain.KilledFlags(rel.Document)
		if len(killed) > 0 {
			audited.Attrs["killed_flags"] = killed
		}
		audited.App, audited.ActorKind, audited.ActorID = appID, actor.Kind, actor.ID
		audited.Outcome, audited.Reason = "success", rel.Comment
		if err := s.recordAudit(ctx, audited); err != nil {
			return err
		}
		if s.publisher == nil {
			return nil
		}
		return s.publisher.PublishRelease(ctx, event.ReleasePublishedData{
			AppID:       appID,
			Env:         env,
			Version:     rel.Version,
			SHA256:      rel.SHA256,
			Comment:     rel.Comment,
			PublishedBy: actor.ID,
			KilledFlags: killed,
		})
	})
	if err != nil {
		return domain.Release{}, err
	}
	s.hub.Notify(appID, env)
	return rel, nil
}

// keepKilled returns doc, which is to follow latest, with every flag killed
// that was when last released, and its canonical JSON and hash. KillFlag
// alone takes a kill switch back.
func (s *Service) keepKilled(ctx context.Context, latest domain.Release, appID, env string, doc vane.Document) (vane.Document, string, string, error) {
	var keep, absent []string
	for key, f := range doc.Flags {
		if f.Killed {
			continue
		}
		if last, ok := latest.Document.Flags[key]; !ok {
			absent = append(absent, key)
		} else if last.Killed {
			keep = append(keep, key)
		}
	}
	// A flag may have been removed while it was killed.
	if latest.Version > 0 && len(absent) > 0 {
		killed, err := s.store.KilledWhenLastReleased(ctx, appID, env, absent)
		if err != nil {
			return vane.Document{}, "", "", err
		}
		keep = append(keep, killed...)
	}
	return domain.SetKilled(doc, true, keep...)
}

func releaseID(rel *domain.Release) string { return fmt.Sprintf("%s@v%d", rel.Env, rel.Version) }
