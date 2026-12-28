package settings

import (
	"context"
	"regexp"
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

// CreateApp is the command input for registering an app for mast to serve.
type CreateApp struct {
	By         appflags.Actor
	ID         string
	EventsOnly bool
}

// Validate checks the app ID syntax before calling Ward or opening a transaction.
func (c CreateApp) Validate() error { return ValidateApp(c.ID) }

type createAppHandler struct{ s *Service }

func (h createAppHandler) prepare(ctx context.Context, c CreateApp) (CreateApp, error) {
	if h.s.Ward != nil {
		switch has, err := h.s.Ward.Has(ctx, c.ID); {
		case err != nil:
			return c, errNoWard
		case !has:
			return c, errAppUnknown
		}
	}
	return c, nil
}

func (h createAppHandler) Handle(ctx context.Context, c CreateApp) (struct{}, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.AddApp(ctx, c.By, App{ID: c.ID, Enabled: true, EventsOnly: c.EventsOnly}, revision)
}

// CreateApp adds an app, once ward says that it has it.
func (s *Service) CreateApp(ctx context.Context, by appflags.Actor, id string, eventsOnly bool) error {
	_, err := s.commands().createApp.Handle(ctx, CreateApp{By: by, ID: id, EventsOnly: eventsOnly})
	return err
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

// SwitchApp is the command input for turning an app on or off.
type SwitchApp struct {
	By appflags.Actor
	ID string
	On bool
}

type switchAppHandler struct{ s *Service }

func (h switchAppHandler) Handle(ctx context.Context, c SwitchApp) (struct{}, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return struct{}{}, err
	}
	a, err := h.s.app(ctx, c.ID)
	if err != nil || a.Enabled == c.On {
		return struct{}{}, err
	}
	a.Enabled = c.On
	action := ActionDisableApp
	if c.On {
		action = ActionEnableApp
	}
	return struct{}{}, h.s.saveApp(ctx, c.By, a, revision, action)
}

// SwitchApp turns an app on or off.
func (s *Service) SwitchApp(ctx context.Context, by appflags.Actor, id string, on bool) error {
	_, err := s.commands().switchApp.Handle(ctx, SwitchApp{By: by, ID: id, On: on})
	return err
}

// SetEventsOnly is the command input for toggling an app's events-only mode.
type SetEventsOnly struct {
	By   appflags.Actor
	ID   string
	Only bool
}

type setEventsOnlyHandler struct{ s *Service }

func (h setEventsOnlyHandler) Handle(ctx context.Context, c SetEventsOnly) (struct{}, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return struct{}{}, err
	}
	a, err := h.s.app(ctx, c.ID)
	if err != nil || a.EventsOnly == c.Only {
		return struct{}{}, err
	}
	action := ActionNotEventsOnly
	if c.Only {
		action = ActionEventsOnly
		keys, err := h.s.Store.Keys(ctx, c.ID)
		if err != nil {
			return struct{}{}, err
		}
		_, webhook, err := h.s.Store.Webhook(ctx, c.ID)
		if err != nil {
			return struct{}{}, err
		}
		if len(keys) > 0 || webhook {
			return struct{}{}, fault.Precondition("the app has keys or a webhook: revoke and remove them first")
		}
	}
	a.EventsOnly = c.Only
	return struct{}{}, h.s.saveApp(ctx, c.By, a, revision, action)
}

// SetEventsOnly limits an app to the platform's events, or takes that back.
func (s *Service) SetEventsOnly(ctx context.Context, by appflags.Actor, id string, only bool) error {
	_, err := s.commands().setEventsOnly.Handle(ctx, SetEventsOnly{By: by, ID: id, Only: only})
	return err
}

// DeleteApp is the command input for deleting an unused app.
type DeleteApp struct {
	By appflags.Actor
	ID string
}

type deleteAppHandler struct{ s *Service }

func (h deleteAppHandler) Handle(ctx context.Context, c DeleteApp) (struct{}, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return struct{}{}, err
	}
	if _, err := h.s.app(ctx, c.ID); err != nil {
		return struct{}{}, err
	}
	switch used, err := h.s.Store.AppUsed(ctx, c.ID); {
	case err != nil:
		return struct{}{}, err
	case used:
		return struct{}{}, errAppUsed
	}
	if err := h.s.Store.DeleteApp(ctx, c.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.By, c.ID, ActionDeleteApp, resourceApp, c.ID, nil)
}

// DeleteApp deletes an app that nothing is stored of. Any other stays, turned
// off: when ward deletes its users, they must go from what is stored.
func (s *Service) DeleteApp(ctx context.Context, by appflags.Actor, id string) error {
	_, err := s.commands().deleteApp.Handle(ctx, DeleteApp{By: by, ID: id})
	return err
}

// AppGone is the command input for removing an app deleted in ward.
type AppGone struct {
	ID string
}

type appGoneHandler struct{ s *Service }

func (h appGoneHandler) Handle(ctx context.Context, c AppGone) (struct{}, error) {
	if _, there, err := h.s.Store.App(ctx, c.ID); err != nil || !there {
		return struct{}{}, err
	}
	return struct{}{}, h.s.change(ctx, func(ctx context.Context, _ int64) error {
		if _, there, err := h.s.Store.App(ctx, c.ID); err != nil || !there {
			return err
		}
		if err := h.s.Store.DeleteApp(ctx, c.ID); err != nil {
			return err
		}
		return h.s.record(ctx, appflags.Actor{Kind: "system", ID: "ward"}, c.ID, ActionDeleteApp, resourceApp, c.ID, nil)
	})
}

// AppGone deletes an app that ward deleted, with its keys and its webhook, whether
// or not something is stored of it. From then on mast does not serve it. An app
// that mast does not serve changes nothing.
func (s *Service) AppGone(ctx context.Context, id string) error {
	_, err := s.commands().appGone.Handle(ctx, AppGone{ID: id})
	return err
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

// SetWardKey is the command input for setting or removing an app's read-only ward key.
type SetWardKey struct {
	By  appflags.Actor
	ID  string
	Key string
}

// Validate checks the ward key format when non-empty.
func (c SetWardKey) Validate() error {
	if key := strings.TrimSpace(c.Key); key != "" {
		return ValidateWardKey(key)
	}
	return nil
}

type setWardKeyHandler struct{ s *Service }

func (h setWardKeyHandler) prepare(ctx context.Context, c SetWardKey) (SetWardKey, error) {
	if c.Key = strings.TrimSpace(c.Key); c.Key != "" {
		if _, err := h.s.app(ctx, c.ID); err != nil {
			return c, err
		}
		if h.s.Ward == nil {
			return c, fault.Precondition("mast has no address of ward to use the key with: set auth.issuer or ward.origin in its configuration first")
		}
		switch ok, err := h.s.Ward.CheckKey(ctx, c.ID, c.Key); {
		case err != nil:
			return c, errNoWard
		case !ok:
			return c, fault.Invalid("ward does not take this as a secret key of the app", nil)
		}
	}
	return c, nil
}

func (h setWardKeyHandler) Handle(ctx context.Context, c SetWardKey) (struct{}, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return struct{}{}, err
	}
	a, err := h.s.app(ctx, c.ID)
	if err != nil || c.Key == "" && a.WardKey == "" {
		return struct{}{}, err
	}
	if err := a.SealWardKey(h.s.Secrets, c.Key); err != nil {
		return struct{}{}, err
	}
	action := ActionSetWardKey
	if c.Key == "" {
		action = ActionRemoveWardKey
	}
	return struct{}{}, h.s.saveApp(ctx, c.By, a, revision, action)
}

// SetWardKey sets the key of an app at ward, once ward says that it is the
// app's, or removes it when key is empty.
func (s *Service) SetWardKey(ctx context.Context, by appflags.Actor, id, key string) error {
	_, err := s.commands().setWardKey.Handle(ctx, SetWardKey{By: by, ID: id, Key: key})
	return err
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
