package events

import (
	"context"
	"strings"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// AliasIdentity links a pre-login anonymous_id to an authenticated ward
// subject_id: what arrived under it until the first link counts as theirs.
func (s *Service) AliasIdentity(ctx context.Context, appID, anonymousID, subjectID string) error {
	a, err := s.alias(appID, anonymousID, subjectID)
	if err != nil {
		return err
	}
	return s.link(ctx, a, func(ctx context.Context) error { return s.store.UpsertAlias(ctx, a) })
}

// link runs store, which links a, unless a's user was deleted.
func (s *Service) link(ctx context.Context, a domain.Alias, store func(context.Context) error) error {
	return s.store.Tx(ctx, func(ctx context.Context) error {
		if err := s.store.LockIdentities(ctx, a.AppID, false); err != nil {
			return err
		}
		gone, _, err := s.store.ErasedIdentities(ctx, a.AppID, []string{a.SubjectID}, nil)
		if err != nil {
			return err
		}
		if len(gone) > 0 {
			return fault.Conflict("the user was deleted")
		}
		return store(ctx)
	})
}

// ClaimIdentity is AliasIdentity for a user who links an anonymous_id to
// themselves: one that is another user's stays theirs.
func (s *Service) ClaimIdentity(ctx context.Context, appID, anonymousID, subjectID string) error {
	a, err := s.alias(appID, anonymousID, subjectID)
	if err != nil {
		return err
	}
	return s.link(ctx, a, func(ctx context.Context) error {
		ok, err := s.store.ClaimAlias(ctx, a)
		if err == nil && !ok {
			err = fault.Conflict("anonymous_id is linked to another user")
		}
		return err
	})
}

func (s *Service) alias(appID, anonymousID, subjectID string) (domain.Alias, error) {
	if err := veto.All(
		veto.Field("app_id", appID, veto.Required, veto.MaxRunes(128)),
		veto.Field("anonymous_id", anonymousID, veto.Required, veto.MaxRunes(128)),
		veto.Field("subject_id", subjectID, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return domain.Alias{}, fault.Invalid(err.Error(), err)
	}
	if strings.ContainsRune(anonymousID+subjectID, 0) {
		return domain.Alias{}, fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	if strings.HasPrefix(subjectID, domain.AnonymousPrefix) {
		return domain.Alias{}, fault.Invalid("subject_id must be a user, not an anonymous ID", nil)
	}
	return domain.Alias{
		AppID:       appID,
		AnonymousID: anonymousID,
		SubjectID:   subjectID,
		CreatedAt:   s.now(),
	}, nil
}
