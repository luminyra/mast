package events

import (
	"context"
	"strings"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// AliasIdentity is the command input for linking a pre-login anonymous_id to
// an authenticated ward subject_id.
type AliasIdentity struct {
	AppID       string
	AnonymousID string
	SubjectID   string
}

// Validate checks the app, anonymous, and subject identifiers before opening a transaction.
func (c AliasIdentity) Validate() error {
	return validateAlias(c.AppID, c.AnonymousID, c.SubjectID)
}

type aliasIdentityHandler struct{ s *Service }

func (h aliasIdentityHandler) Handle(ctx context.Context, c AliasIdentity) (struct{}, error) {
	a := domain.Alias{
		AppID:       c.AppID,
		AnonymousID: c.AnonymousID,
		SubjectID:   c.SubjectID,
		CreatedAt:   h.s.now(),
	}
	return struct{}{}, h.s.linkInTx(ctx, a, func(ctx context.Context) error { return h.s.store.UpsertAlias(ctx, a) })
}

// AliasIdentity links a pre-login anonymous_id to an authenticated ward
// subject_id: what arrived under it until the first link counts as theirs.
func (s *Service) AliasIdentity(ctx context.Context, appID, anonymousID, subjectID string) error {
	_, err := s.commands().aliasIdentity.Handle(ctx, AliasIdentity{AppID: appID, AnonymousID: anonymousID, SubjectID: subjectID})
	return err
}

// ClaimIdentity is the command input for a user linking an anonymous_id to
// themselves without taking one that belongs to another user.
type ClaimIdentity struct {
	AppID       string
	AnonymousID string
	SubjectID   string
}

// Validate checks the app, anonymous, and subject identifiers before opening a transaction.
func (c ClaimIdentity) Validate() error {
	return validateAlias(c.AppID, c.AnonymousID, c.SubjectID)
}

type claimIdentityHandler struct{ s *Service }

func (h claimIdentityHandler) Handle(ctx context.Context, c ClaimIdentity) (struct{}, error) {
	a := domain.Alias{
		AppID:       c.AppID,
		AnonymousID: c.AnonymousID,
		SubjectID:   c.SubjectID,
		CreatedAt:   h.s.now(),
	}
	return struct{}{}, h.s.linkInTx(ctx, a, func(ctx context.Context) error {
		ok, err := h.s.store.ClaimAlias(ctx, a)
		if err == nil && !ok {
			err = fault.Conflict("anonymous_id is linked to another user")
		}
		return err
	})
}

// ClaimIdentity is AliasIdentity for a user who links an anonymous_id to
// themselves: one that is another user's stays theirs.
func (s *Service) ClaimIdentity(ctx context.Context, appID, anonymousID, subjectID string) error {
	_, err := s.commands().claimIdentity.Handle(ctx, ClaimIdentity{AppID: appID, AnonymousID: anonymousID, SubjectID: subjectID})
	return err
}

// linkInTx runs store, which links a, inside the active transaction of ctx,
// unless a's user was deleted.
func (s *Service) linkInTx(ctx context.Context, a domain.Alias, store func(context.Context) error) error {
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
}

func validateAlias(appID, anonymousID, subjectID string) error {
	if err := veto.All(
		veto.Field("app_id", appID, veto.Required, veto.MaxRunes(128)),
		veto.Field("anonymous_id", anonymousID, veto.Required, veto.MaxRunes(domain.MaxIdentity)),
		veto.Field("subject_id", subjectID, veto.Required, veto.MaxRunes(domain.MaxIdentity)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if strings.ContainsRune(anonymousID+subjectID, 0) {
		return fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	if strings.HasPrefix(subjectID, domain.AnonymousPrefix) {
		return fault.Invalid("subject_id must be a user, not an anonymous ID", nil)
	}
	return nil
}
