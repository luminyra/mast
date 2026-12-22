package events

import (
	"context"
	"strings"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// AliasIdentity links a pre-login anonymous_id to an authenticated ward subject_id.
func (s *Service) AliasIdentity(ctx context.Context, appID, anonymousID, subjectID string) error {
	if err := veto.All(
		veto.Field("app_id", appID, veto.Required, veto.MaxRunes(128)),
		veto.Field("anonymous_id", anonymousID, veto.Required, veto.MaxRunes(128)),
		veto.Field("subject_id", subjectID, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if strings.ContainsRune(anonymousID+subjectID, 0) {
		return fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	return s.store.UpsertAlias(ctx, domain.Alias{
		AppID:       appID,
		AnonymousID: anonymousID,
		SubjectID:   subjectID,
		CreatedAt:   s.now(),
	})
}
