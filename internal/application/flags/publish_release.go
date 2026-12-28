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

// PublishRelease is the command input for publishing the next immutable release.
type PublishRelease struct {
	AppID       string
	Env         string
	Publication Publication
	Actor       Actor
}

func (c PublishRelease) envScope() (string, string) { return c.AppID, c.Env }

// Validate checks the environment name before opening a transaction.
func (c PublishRelease) Validate() error { return domain.ValidateEnv(c.Env) }

type publishReleaseHandler struct{ s *Service }

func (h publishReleaseHandler) Handle(ctx context.Context, c PublishRelease) (domain.Release, error) {
	p := c.Publication
	return h.s.releaseInTx(ctx, c.AppID, c.Env, 0, c.Actor.norm(), func(ctx context.Context, latest view, rel *domain.Release) (AuditEvent, error) {
		if p.BaseVersion != latest.Version {
			return AuditEvent{}, errReleased(latest.Version)
		}
		raw := p.DocumentJSON
		if raw == "" || p.DraftRevision != 0 {
			draft, ok, err := h.s.store.GetDraft(ctx, c.AppID, c.Env)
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
		if rel.Document, rel.RawJSON, rel.SHA256, err = h.s.keepKilled(ctx, latest, doc); err != nil {
			return AuditEvent{}, err
		}
		if p.DraftRevision != 0 {
			if _, err := h.s.store.DeleteDraft(ctx, c.AppID, c.Env); err != nil {
				return AuditEvent{}, err
			}
		}
		rel.Comment = p.Comment
		return AuditEvent{
			Action:     "flag.release.published",
			Resource:   "release",
			ResourceID: releaseID(rel),
			Attrs:      map[string]any{"env": c.Env, "version": rel.Version, "sha256": rel.SHA256, "flag_count": len(rel.Document.Flags)},
		}, nil
	})
}

// PublishRelease publishes p as the next immutable release version. It is a
// conflict when another release or draft than p names is current. A flag that
// is killed stays so, whatever p says. While the latest release cannot be read,
// nothing is published: what it changed would be undone without a word.
func (s *Service) PublishRelease(ctx context.Context, appID, env string, p Publication, actor Actor) (domain.Release, error) {
	return s.commands().publishRelease.Handle(ctx, PublishRelease{
		AppID:       appID,
		Env:         env,
		Publication: p,
		Actor:       actor,
	})
}
