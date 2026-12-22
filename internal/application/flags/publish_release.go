package flags

import (
	"context"
	"fmt"

	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// Publication is what PublishRelease publishes, and what it was made from.
type Publication struct {
	Comment string
	// DocumentJSON is the document to publish; empty publishes the draft.
	DocumentJSON string
	// BaseVersion is the latest release, 0 before the first.
	BaseVersion int64
	// DraftRevision is the draft that this settles, which is deleted. It may
	// be 0 with a DocumentJSON, which leaves a saved draft alone.
	DraftRevision int64
}

// PublishRelease publishes p as the next immutable release version. It is a
// conflict when another release or draft than p names is current, so that a
// draft cannot take back a kill switch thrown after it was started.
func (s *Service) PublishRelease(ctx context.Context, appID, env string, p Publication, actor Actor) (domain.Release, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Release{}, err
	}
	actor = actor.norm()
	var rel domain.Release
	err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		latest, _, err := s.store.LatestRelease(ctx, appID, env)
		if err != nil {
			return err
		}
		if p.BaseVersion != latest.Version {
			return errReleased(latest.Version)
		}
		raw := p.DocumentJSON
		if raw == "" || p.DraftRevision != 0 {
			draft, ok, err := s.store.GetDraft(ctx, appID, env)
			switch {
			case err != nil:
				return err
			case !ok && p.DraftRevision == 0:
				return fault.Invalid("no draft to publish", nil)
			case draft.Revision != p.DraftRevision:
				return errDraftChanged()
			case raw == "" && draft.BaseVersion != latest.Version:
				return errReleased(latest.Version)
			case raw == "":
				raw = draft.RawJSON
			}
		}
		doc, canon, sha, err := domain.ParseDocument(raw)
		if err != nil {
			return err
		}

		rel = domain.Release{
			AppID:       appID,
			Env:         env,
			Version:     latest.Version + 1,
			Document:    doc,
			RawJSON:     canon,
			SHA256:      sha,
			Comment:     p.Comment,
			PublishedBy: actor.ID,
			PublishedAt: s.now(),
		}
		if err := s.store.CreateRelease(ctx, rel); err != nil {
			return err
		}
		if p.DraftRevision != 0 {
			if _, err := s.store.DeleteDraft(ctx, appID, env); err != nil {
				return err
			}
		}
		if err := s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			Action:     "flag.release.published",
			Resource:   "release",
			ResourceID: fmt.Sprintf("%s@v%d", env, rel.Version),
			Outcome:    "success",
			Reason:     p.Comment,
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
				Comment:     p.Comment,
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
