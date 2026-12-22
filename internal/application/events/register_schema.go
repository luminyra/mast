package events

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RegisterSchema validates and upserts an event schema for an app.
func (s *Service) RegisterSchema(ctx context.Context, schema domain.Schema, actor Actor) (domain.Schema, error) {
	if err := schema.Validate(); err != nil {
		return domain.Schema{}, err
	}
	schema.UpdatedAt = s.now()
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		if err := s.store.UpsertSchema(ctx, schema); err != nil {
			return err
		}
		return s.recordSchema(ctx, "schema.registered", schema.AppID, schema.Name, actor,
			map[string]any{"strict": schema.Strict, "field_count": len(schema.Fields)})
	})
	if err != nil {
		return domain.Schema{}, err
	}
	return schema, nil
}

// ListSchemas returns every registered schema for appID.
func (s *Service) ListSchemas(ctx context.Context, appID string) ([]domain.Schema, error) {
	return s.store.ListSchemas(ctx, appID)
}

// DeleteSchema deletes a schema by name.
func (s *Service) DeleteSchema(ctx context.Context, appID, name string, actor Actor) (bool, error) {
	var deleted bool
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		var err error
		if deleted, err = s.store.DeleteSchema(ctx, appID, name); err != nil || !deleted {
			return err
		}
		return s.recordSchema(ctx, "schema.deleted", appID, name, actor, nil)
	})
	return deleted, err
}

func (s *Service) recordSchema(ctx context.Context, action, appID, name string, actor Actor, attrs map[string]any) error {
	if s.audit == nil {
		return nil
	}
	return s.audit.Record(ctx, AuditEvent{
		App: appID, ActorKind: actor.Kind, ActorID: actor.ID,
		Action: action, Resource: "schema", ResourceID: name, Outcome: "success", Attrs: attrs,
	})
}
