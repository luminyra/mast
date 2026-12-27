package settings

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/conf/stored"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/fault"
)

var (
	errNoApp      = fault.NotFound("mast does not serve an app with this ID")
	errAppUsed    = fault.Precondition("something is stored of this app, such as flags or events: turn it off instead")
	errNoWard     = fault.Unavailable("ward does not answer: try again when it does")
	errEventsOnly = fault.Precondition("mast only takes the platform's events of this app: allow more for it first")
	errAppUnknown = fault.Invalid("ward has no app with this ID", nil)
)

var appID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidateApp checks the ID of an app.
func ValidateApp(id string) error {
	if !appID.MatchString(id) {
		return fault.Invalid("app_id must be the app's ID at ward: 1 to 64 letters, digits and ._-", nil)
	}
	return nil
}

// Apps lists the apps by ID, with how each is set up.
func (s *Service) Apps(ctx context.Context) (Everything, error) { return s.Store.Everything(ctx) }

// CreateApp adds an app, once ward says that it has it.
func (s *Service) CreateApp(ctx context.Context, by appflags.Actor, id string, eventsOnly bool) error {
	if err := ValidateApp(id); err != nil {
		return err
	}
	if s.Ward != nil {
		switch has, err := s.Ward.Has(ctx, id); {
		case err != nil:
			return errNoWard
		case !has:
			return errAppUnknown
		}
	}
	return s.change(ctx, func(ctx context.Context, revision int64) error {
		return s.AddApp(ctx, by, App{ID: id, Enabled: true, EventsOnly: eventsOnly}, revision)
	})
}

// AddApp stores a new app at a revision, in the transaction of ctx.
func (s *Service) AddApp(ctx context.Context, by appflags.Actor, a App, revision int64) error {
	switch _, there, err := s.Store.App(ctx, a.ID); {
	case err != nil:
		return err
	case there:
		return fault.Conflict("mast serves this app already")
	}
	now := s.now()
	a.Revision, a.CreateTime, a.UpdateTime = revision, now, now
	if err := s.Store.AddApp(ctx, a); err != nil {
		return err
	}
	return s.record(ctx, by, a.ID, ActionCreateApp, resourceApp, a.ID, map[string]any{"events_only": a.EventsOnly})
}

// app returns an app to change.
func (s *Service) app(ctx context.Context, id string) (App, error) {
	a, there, err := s.Store.App(ctx, id)
	if err == nil && !there {
		err = errNoApp
	}
	return a, err
}

func (s *Service) saveApp(ctx context.Context, by appflags.Actor, a App, revision int64, action string) error {
	a.Revision, a.UpdateTime = revision, s.now()
	if err := s.Store.SaveApp(ctx, a); err != nil {
		return err
	}
	return s.record(ctx, by, a.ID, action, resourceApp, a.ID, nil)
}

// SwitchApp turns an app on or off.
func (s *Service) SwitchApp(ctx context.Context, by appflags.Actor, id string, on bool) error {
	return s.change(ctx, func(ctx context.Context, revision int64) error {
		a, err := s.app(ctx, id)
		if err != nil || a.Enabled == on {
			return err
		}
		a.Enabled = on
		action := ActionDisableApp
		if on {
			action = ActionEnableApp
		}
		return s.saveApp(ctx, by, a, revision, action)
	})
}

// SetEventsOnly limits an app to the platform's events, or takes that back.
func (s *Service) SetEventsOnly(ctx context.Context, by appflags.Actor, id string, only bool) error {
	return s.change(ctx, func(ctx context.Context, revision int64) error {
		a, err := s.app(ctx, id)
		if err != nil || a.EventsOnly == only {
			return err
		}
		action := ActionNotEventsOnly
		if only {
			action = ActionEventsOnly
			keys, err := s.Store.Keys(ctx, id)
			if err != nil {
				return err
			}
			_, webhook, err := s.Store.Webhook(ctx, id)
			if err != nil {
				return err
			}
			if len(keys) > 0 || webhook {
				return fault.Precondition("the app has keys or a webhook: revoke and remove them first")
			}
		}
		a.EventsOnly = only
		return s.saveApp(ctx, by, a, revision, action)
	})
}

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

// DeleteApp deletes an app that nothing is stored of. Any other stays, turned
// off: when ward deletes its users, they must go from what is stored.
func (s *Service) DeleteApp(ctx context.Context, by appflags.Actor, id string) error {
	return s.change(ctx, func(ctx context.Context, _ int64) error {
		if _, err := s.app(ctx, id); err != nil {
			return err
		}
		switch used, err := s.Store.AppUsed(ctx, id); {
		case err != nil:
			return err
		case used:
			return errAppUsed
		}
		if err := s.Store.DeleteApp(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, by, id, ActionDeleteApp, resourceApp, id, nil)
	})
}

// AppGone deletes an app that ward deleted, with its keys and its webhook, whether
// or not something is stored of it. From then on mast does not serve it. An app
// that mast does not serve changes nothing.
func (s *Service) AppGone(ctx context.Context, id string) error {
	if _, there, err := s.Store.App(ctx, id); err != nil || !there {
		return err
	}
	return s.change(ctx, func(ctx context.Context, _ int64) error {
		if _, there, err := s.Store.App(ctx, id); err != nil || !there {
			return err
		}
		if err := s.Store.DeleteApp(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, appflags.Actor{Kind: "system", ID: "ward"}, id, ActionDeleteApp, resourceApp, id, nil)
	})
}

// WardKeyPrefix starts the secret keys of ward's that only read. mast needs no
// more, and any other could give a user of the app any role.
const WardKeyPrefix = "rk_"

// ValidateWardKey checks that key looks like a secret key of ward's that only
// reads.
func ValidateWardKey(key string) error {
	if !strings.HasPrefix(key, WardKeyPrefix) || len(key) > 256 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fault.Invalid("key must be a secret key of the app at ward that only reads, which starts with rk_", nil)
	}
	return nil
}

// SetWardKey sets the key of an app at ward, once ward says that it is the
// app's, or removes it when key is empty.
func (s *Service) SetWardKey(ctx context.Context, by appflags.Actor, id, key string) error {
	if key = strings.TrimSpace(key); key != "" {
		if err := ValidateWardKey(key); err != nil {
			return err
		}
		if _, err := s.app(ctx, id); err != nil {
			return err
		}
		if s.Ward == nil {
			return fault.Precondition("mast has no address of ward to use the key with: set auth.issuer or ward.origin in its configuration first")
		}
		switch ok, err := s.Ward.CheckKey(ctx, id, key); {
		case err != nil:
			return errNoWard
		case !ok:
			return fault.Invalid("ward does not take this as a secret key of the app", nil)
		}
	}
	return s.change(ctx, func(ctx context.Context, revision int64) error {
		a, err := s.app(ctx, id)
		if err != nil || key == "" && a.WardKey == "" {
			return err
		}
		if err := a.SealWardKey(s.Secrets, key); err != nil {
			return err
		}
		action := ActionSetWardKey
		if key == "" {
			action = ActionRemoveWardKey
		}
		return s.saveApp(ctx, by, a, revision, action)
	})
}

const wardKey = "ward_key"

// WardKeyBinding is what the ward key of app is sealed with. It goes to ward
// alone, whose address is in mast's configuration, so that there is nothing
// else to bind it to.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// SealWardKey sets the ward key of a, whose ID must be set.
func (a *App) SealWardKey(sealer stored.Sealer, key string) error {
	secrets := map[string]string{}
	if key != "" {
		secrets[wardKey] = key
	}
	v, err := stored.Seal(sealer, WardKeyBinding(a.ID), nil, secrets)
	a.WardKey, a.WardKeyHint = v.Sealed, v.Hints[wardKey]
	return err
}

// OpenWardKey returns the ward key, empty without one, or stored.ErrSealed.
func (a App) OpenWardKey(sealer stored.Sealer) (string, error) {
	values, err := a.SealedWardKey().Secrets(sealer, WardKeyBinding(a.ID))
	return values[wardKey], err
}

// SealedWardKey is the ward key as values that are stored.
func (a App) SealedWardKey() stored.Values { return stored.Values{Sealed: a.WardKey} }
