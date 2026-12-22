package events

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RegisterSchema validates and upserts an event schema for an app.
func (s *Service) RegisterSchema(ctx context.Context, schema domain.Schema) (domain.Schema, error) {
	if err := schema.Validate(); err != nil {
		return domain.Schema{}, err
	}
	schema.UpdatedAt = s.now()
	if err := s.store.UpsertSchema(ctx, schema); err != nil {
		return domain.Schema{}, err
	}
	return schema, nil
}

// ListSchemas returns every registered schema for appID.
func (s *Service) ListSchemas(ctx context.Context, appID string) ([]domain.Schema, error) {
	return s.store.ListSchemas(ctx, appID)
}

// DeleteSchema deletes a schema by name.
func (s *Service) DeleteSchema(ctx context.Context, appID, name string) (bool, error) {
	return s.store.DeleteSchema(ctx, appID, name)
}
