package flags

import (
	"context"
	"errors"
	"fmt"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// PutDraft is the command input for validating and saving a draft for (AppID, Env).
type PutDraft struct {
	AppID            string
	Env              string
	DocumentJSON     string
	ExpectedBase     int64
	ExpectedRevision int64
	Actor            Actor
}

func (c PutDraft) envScope() (string, string) { return c.AppID, c.Env }

// Validate checks the environment and document syntax before opening a transaction.
func (c PutDraft) Validate() error {
	if err := domain.ValidateEnv(c.Env); err != nil {
		return err
	}
	_, _, _, err := domain.ParseDocument(c.DocumentJSON)
	return err
}

type putDraftHandler struct{ s *Service }

func (h putDraftHandler) Handle(ctx context.Context, c PutDraft) (domain.Draft, error) {
	doc, _, _, err := domain.ParseDocument(c.DocumentJSON)
	if err != nil {
		return domain.Draft{}, err
	}
	actor := c.Actor.norm()
	latest, err := h.s.read(ctx, c.AppID, c.Env)
	if err != nil {
		return domain.Draft{}, err
	}
	if latest.unreadable > 0 {
		return domain.Draft{}, latest.errUnreadable("no draft can be made from it")
	}
	baseVer := latest.Version // 0 before the first
	if c.ExpectedBase != baseVer {
		return domain.Draft{}, errReleased(baseVer)
	}
	if old, _, err := h.s.store.GetDraft(ctx, c.AppID, c.Env); err != nil {
		return domain.Draft{}, draftError(err)
	} else if old.Revision != c.ExpectedRevision {
		return domain.Draft{}, errDraftChanged()
	}
	kept, canon, _, err := h.s.keepKilled(ctx, latest, doc)
	if err != nil {
		return domain.Draft{}, err
	}
	saved := domain.Draft{
		AppID:       c.AppID,
		Env:         c.Env,
		Document:    kept,
		RawJSON:     canon,
		BaseVersion: baseVer,
		UpdatedBy:   actor.ID,
		UpdatedAt:   h.s.now(),
	}
	if saved.Revision, err = h.s.store.SaveDraft(ctx, saved); err != nil {
		return domain.Draft{}, err
	}
	if err := h.s.recordAudit(ctx, AuditEvent{
		App:        c.AppID,
		ActorKind:  actor.Kind,
		ActorID:    actor.ID,
		Action:     "flag.draft.updated",
		Resource:   "env",
		ResourceID: c.Env,
		Outcome:    "success",
		Attrs:      map[string]any{"base_version": baseVer, "flag_count": len(doc.Flags)},
	}); err != nil {
		return domain.Draft{}, err
	}
	return saved, nil
}

// PutDraft validates and saves a draft for (appID, env). It is a conflict when
// expectedBase is not the latest release, 0 before the first, or when
// expectedRevision is not the saved draft's, 0 for none. Flags that are killed
// are so in the draft, too, as they will be once it is published.
func (s *Service) PutDraft(ctx context.Context, appID, env, documentJSON string, expectedBase, expectedRevision int64, actor Actor) (domain.Draft, error) {
	return s.commands().putDraft.Handle(ctx, PutDraft{
		AppID:            appID,
		Env:              env,
		DocumentJSON:     documentJSON,
		ExpectedBase:     expectedBase,
		ExpectedRevision: expectedRevision,
		Actor:            actor,
	})
}

// draftError puts it in words that a saved draft cannot be read.
func draftError(err error) error {
	if errors.Is(err, domain.ErrUnreadable) {
		return fault.Precondition("the saved draft cannot be read by this mast: discard it, or run a mast that can")
	}
	return err
}

// errReleased and errDraftChanged say that what a change was made from is no
// longer how things stand.
func errReleased(latest int64) error {
	return fault.Conflict(fmt.Sprintf("the latest release is now v%d; reload it and try again", latest))
}

func errDraftChanged() error {
	return fault.Conflict("the draft has changed; reload it and try again")
}

// DiscardDraft is the command input for deleting an unpublished draft.
type DiscardDraft struct {
	AppID            string
	Env              string
	ExpectedRevision int64
	Actor            Actor
}

func (c DiscardDraft) envScope() (string, string) { return c.AppID, c.Env }

// Validate checks the environment name before opening a transaction.
func (c DiscardDraft) Validate() error { return domain.ValidateEnv(c.Env) }

type discardDraftHandler struct{ s *Service }

func (h discardDraftHandler) Handle(ctx context.Context, c DiscardDraft) (bool, error) {
	actor := c.Actor.norm()
	if c.ExpectedRevision != 0 {
		if d, _, err := h.s.store.GetDraft(ctx, c.AppID, c.Env); err != nil && !errors.Is(err, domain.ErrUnreadable) {
			return false, err
		} else if d.Revision != c.ExpectedRevision {
			return false, errDraftChanged()
		}
	}
	discarded, err := h.s.store.DeleteDraft(ctx, c.AppID, c.Env)
	if err != nil || !discarded {
		return discarded, err
	}
	if err := h.s.recordAudit(ctx, AuditEvent{
		App:        c.AppID,
		ActorKind:  actor.Kind,
		ActorID:    actor.ID,
		Action:     "flag.draft.discarded",
		Resource:   "env",
		ResourceID: c.Env,
		Outcome:    "success",
	}); err != nil {
		return false, err
	}
	return true, nil
}

// DiscardDraft deletes the unpublished draft for (appID, env), if any. When
// expectedRevision is not 0, a draft at any other is a conflict. It need not be
// one that can be read.
func (s *Service) DiscardDraft(ctx context.Context, appID, env string, expectedRevision int64, actor Actor) (bool, error) {
	return s.commands().discardDraft.Handle(ctx, DiscardDraft{
		AppID:            appID,
		Env:              env,
		ExpectedRevision: expectedRevision,
		Actor:            actor,
	})
}
