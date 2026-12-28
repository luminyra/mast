package events

import (
	"context"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// RegisterSchema is the command input for validating and upserting an event schema.
type RegisterSchema struct {
	Schema domain.Schema
	Actor  Actor
}

// Validate checks schema invariants before opening a transaction.
func (c RegisterSchema) Validate() error { return c.Schema.Validate() }

type registerSchemaHandler struct{ s *Service }

func (h registerSchemaHandler) Handle(ctx context.Context, c RegisterSchema) (domain.Schema, error) {
	schema := c.Schema
	schema.UpdatedAt = h.s.now()
	if err := h.s.store.UpsertSchema(ctx, schema); err != nil {
		return domain.Schema{}, err
	}
	if err := h.s.recordSchema(ctx, "schema.registered", schema.AppID, schema.Name, c.Actor,
		map[string]any{"strict": schema.Strict, "field_count": len(schema.Fields)}); err != nil {
		return domain.Schema{}, err
	}
	return schema, nil
}

// RegisterSchema validates and upserts an event schema for an app.
func (s *Service) RegisterSchema(ctx context.Context, schema domain.Schema, actor Actor) (domain.Schema, error) {
	return s.commands().registerSchema.Handle(ctx, RegisterSchema{Schema: schema, Actor: actor})
}

// DeleteSchema is the command input for deleting a schema by name.
type DeleteSchema struct {
	AppID string
	Name  string
	Actor Actor
}

type deleteSchemaHandler struct{ s *Service }

func (h deleteSchemaHandler) Handle(ctx context.Context, c DeleteSchema) (bool, error) {
	deleted, err := h.s.store.DeleteSchema(ctx, c.AppID, c.Name)
	if err != nil || !deleted {
		return deleted, err
	}
	if err := h.s.recordSchema(ctx, "schema.deleted", c.AppID, c.Name, c.Actor, nil); err != nil {
		return false, err
	}
	return true, nil
}

// DeleteSchema deletes a schema by name.
func (s *Service) DeleteSchema(ctx context.Context, appID, name string, actor Actor) (bool, error) {
	return s.commands().deleteSchema.Handle(ctx, DeleteSchema{AppID: appID, Name: name, Actor: actor})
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
