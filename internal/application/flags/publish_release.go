package flags

import (
	"context"
	"fmt"

	"github.com/luminyra/mast/api/event"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/vane"
)

// PublishRelease publishes either the provided documentJSON (when non-empty) or
// the currently saved draft as the next immutable release version.
func (s *Service) PublishRelease(ctx context.Context, appID, env, comment, documentJSON string, actor Actor) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	actor = actor.norm()
	var rel domain.Release
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		latest, ok, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return err
		}
		var nextVersion int64 = 1
		if ok {
			nextVersion = latest.Version + 1
		}

		var (
			doc   vane.Document
			canon string
			sha   string
		)
		if documentJSON != "" {
			doc, canon, sha, err = domain.ParseDocument(documentJSON)
			if err != nil {
				return err
			}
		} else {
			draft, hasDraft, err := s.store.GetDraft(ctx, appID, env)
			if err != nil {
				return err
			}
			if !hasDraft {
				return domain.ErrInvalid("no draft to publish", nil)
			}
			doc, canon, sha, err = domain.ParseDocument(draft.RawJSON)
			if err != nil {
				return err
			}
		}

		rel = domain.Release{
			AppID:       appID,
			Env:         env,
			Version:     nextVersion,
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
		if _, err := s.store.DeleteDraft(ctx, appID, env); err != nil {
			return err
		}
		if err := s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			Action:     "flag.release.published",
			Resource:   "release",
			ResourceID: fmt.Sprintf("%s@v%d", env, rel.Version),
			Outcome:    "success",
			Reason:     comment,
			Attrs:      map[string]any{"env": env, "version": rel.Version, "sha256": rel.SHA256, "flag_count": len(doc.Flags)},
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
