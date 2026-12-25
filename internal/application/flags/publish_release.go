package flags

import (
	"context"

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
// conflict when another release or draft than p names is current. A flag that
// is killed stays so, whatever p says. While the latest release cannot be read,
// nothing is published: what it changed would be undone without a word.
func (s *Service) PublishRelease(ctx context.Context, appID, env string, p Publication, actor Actor) (domain.Release, error) {
	return s.release(ctx, appID, env, 0, actor.norm(), func(ctx context.Context, latest view, rel *domain.Release) (AuditEvent, error) {
		if p.BaseVersion != latest.Version {
			return AuditEvent{}, errReleased(latest.Version)
		}
		raw := p.DocumentJSON
		if raw == "" || p.DraftRevision != 0 {
			draft, ok, err := s.store.GetDraft(ctx, appID, env)
			switch {
			case err != nil:
				return AuditEvent{}, draftError(err)
			case !ok && p.DraftRevision == 0:
				return AuditEvent{}, fault.Invalid("no draft to publish", nil)
			case draft.Revision != p.DraftRevision:
				return AuditEvent{}, errDraftChanged()
			case raw == "" && draft.BaseVersion != latest.Version:
				return AuditEvent{}, errReleased(latest.Version)
			case raw == "":
				raw = draft.RawJSON
			}
		}
		doc, _, _, err := domain.ParseDocument(raw)
		if err != nil {
			return AuditEvent{}, err
		}
		if rel.Document, rel.RawJSON, rel.SHA256, err = s.keepKilled(ctx, latest, doc); err != nil {
			return AuditEvent{}, err
		}
		if p.DraftRevision != 0 {
			if _, err := s.store.DeleteDraft(ctx, appID, env); err != nil {
				return AuditEvent{}, err
			}
		}
		rel.Comment = p.Comment
		return AuditEvent{
			Action:     "flag.release.published",
			Resource:   "release",
			ResourceID: releaseID(rel),
			Attrs:      map[string]any{"env": env, "version": rel.Version, "sha256": rel.SHA256, "flag_count": len(rel.Document.Flags)},
		}, nil
	})
}
