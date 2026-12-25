package flags

import (
	"context"
	"errors"
	"fmt"

	"github.com/luminyra/mast/internal/domain/fault"
	domain "github.com/luminyra/mast/internal/domain/flags"
)

// GetDraft returns the current unpublished draft, Unreadable when it is, or
// synthesizes one from the latest release.
func (s *Service) GetDraft(ctx context.Context, appID, env string) (domain.Draft, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Draft{}, err
	}
	if d, ok, err := s.store.GetDraft(ctx, appID, env); err != nil && !errors.Is(err, domain.ErrUnreadable) {
		return domain.Draft{}, err
	} else if ok {
		return d, nil
	}
	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return domain.Draft{}, err
	}
	return domain.Draft{
		AppID:       appID,
		Env:         env,
		Document:    rel.Document,
		RawJSON:     rel.RawJSON,
		BaseVersion: rel.Version,
		UpdatedAt:   rel.PublishedAt,
	}, nil
}

// PutDraft validates and saves a draft for (appID, env). It is a conflict when
// expectedBase is not the latest release, 0 before the first, or when
// expectedRevision is not the saved draft's, 0 for none. Flags that are killed
// are so in the draft, too, as they will be once it is published.
func (s *Service) PutDraft(ctx context.Context, appID, env, documentJSON string, expectedBase, expectedRevision int64, actor Actor) (domain.Draft, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return domain.Draft{}, err
	}
	doc, _, _, err := domain.ParseDocument(documentJSON)
	if err != nil {
		return domain.Draft{}, err
	}
	actor = actor.norm()
	var saved domain.Draft
	err = s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		latest, err := s.read(ctx, appID, env)
		if err != nil {
			return err
		}
		if latest.unreadable > 0 {
			return latest.errUnreadable("no draft can be made from it")
		}
		baseVer := latest.Version // 0 before the first
		if expectedBase != baseVer {
			return errReleased(baseVer)
		}
		if old, _, err := s.store.GetDraft(ctx, appID, env); err != nil {
			return draftError(err)
		} else if old.Revision != expectedRevision {
			return errDraftChanged()
		}
		kept, canon, _, err := s.keepKilled(ctx, latest, doc)
		if err != nil {
			return err
		}
		saved = domain.Draft{
			AppID:       appID,
			Env:         env,
			Document:    kept,
			RawJSON:     canon,
			BaseVersion: baseVer,
			UpdatedBy:   actor.ID,
			UpdatedAt:   s.now(),
		}
		if saved.Revision, err = s.store.SaveDraft(ctx, saved); err != nil {
			return err
		}
		return s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			Action:     "flag.draft.updated",
			Resource:   "env",
			ResourceID: env,
			Outcome:    "success",
			Attrs:      map[string]any{"base_version": baseVer, "flag_count": len(doc.Flags)},
		})
	})
	return saved, err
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

// DiscardDraft deletes the unpublished draft for (appID, env), if any. When
// expectedRevision is not 0, a draft at any other is a conflict. It need not be
// one that can be read.
func (s *Service) DiscardDraft(ctx context.Context, appID, env string, expectedRevision int64, actor Actor) (bool, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return false, err
	}
	actor = actor.norm()
	var discarded bool
	err := s.store.Tx(ctx, appID, env, func(ctx context.Context) error {
		if expectedRevision != 0 {
			if d, _, err := s.store.GetDraft(ctx, appID, env); err != nil && !errors.Is(err, domain.ErrUnreadable) {
				return err
			} else if d.Revision != expectedRevision {
				return errDraftChanged()
			}
		}
		var err error
		discarded, err = s.store.DeleteDraft(ctx, appID, env)
		if err != nil || !discarded {
			return err
		}
		return s.recordAudit(ctx, AuditEvent{
			App:        appID,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			Action:     "flag.draft.discarded",
			Resource:   "env",
			ResourceID: env,
			Outcome:    "success",
		})
	})
	return discarded, err
}

// DiffDraft compares the current draft against the latest published release.
func (s *Service) DiffDraft(ctx context.Context, appID, env string) (int64, []domain.Change, error) {
	if err := domain.ValidateEnv(env); err != nil {
		return 0, nil, err
	}
	rel, err := s.GetRelease(ctx, appID, env, 0)
	if err != nil {
		return 0, nil, err
	}
	draft, ok, err := s.store.GetDraft(ctx, appID, env)
	if err != nil {
		return 0, nil, draftError(err)
	}
	if !ok {
		return rel.Version, nil, nil
	}
	changes, err := domain.DiffDocuments(rel.Document, draft.Document)
	return rel.Version, changes, err
}
