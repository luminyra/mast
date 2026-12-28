package settings

import (
	"context"
	"slices"
)

// Apps lists the apps by ID, with how each is set up.
func (s *Service) Apps(ctx context.Context) (Everything, error) { return s.Store.Everything(ctx) }

// DeletedApps returns the apps that were deleted and are not served again.
func (s *Service) DeletedApps(ctx context.Context) ([]Done, error) {
	list, err := s.Audit.Last(ctx, ActionDeleteApp, 100)
	if err != nil {
		return nil, err
	}
	apps, err := s.Store.Apps(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, a := range apps {
		seen[a.ID] = true
	}
	return slices.DeleteFunc(list, func(d Done) bool {
		again := seen[d.App]
		seen[d.App] = true
		return again
	}), nil
}

// Keys lists the keys of an app, the oldest first.
func (s *Service) Keys(ctx context.Context, app string) ([]Key, error) {
	if _, err := s.app(ctx, app); err != nil {
		return nil, err
	}
	return s.Store.Keys(ctx, app)
}

// Webhook returns that of an app, false without one.
func (s *Service) Webhook(ctx context.Context, app string) (Webhook, bool, error) {
	if _, err := s.app(ctx, app); err != nil {
		return Webhook{}, false, err
	}
	return s.Store.Webhook(ctx, app)
}
