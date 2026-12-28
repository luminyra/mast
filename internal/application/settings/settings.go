// Package settings is the use cases of what operators set up in mast's web
// console: which apps of ward mast serves, with the keys of their backends and
// their webhooks. All of it is in the database, and a change holds for every
// replica within about a second; package live keeps what calls are answered
// with.
//
// Keys are kept as digests, and the other secrets sealed. None can be read
// back: what is shown of one is its hint. Every change is in the app's audit
// log, by the names of what changed and without a value.
package settings

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luminyra/conf/stored"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/writ"
)

const (
	// MaxKeys bounds the keys of an app.
	MaxKeys = 50
	// MaxOverlap is how long a webhook's secret may stay in use after another
	// took its place.
	MaxOverlap = 7 * 24 * time.Hour
)

// ErrUnreadable marks settings that the database has in a form that this
// version of mast cannot read, such as after a change by hand.
var ErrUnreadable = errors.New("the stored settings cannot be read")

// App is an app of ward that mast serves.
type App struct {
	// ID is the app's ID at ward, the aud of its access tokens.
	ID string
	// Enabled says that the app's keys and users may call mast, and that its
	// events are taken and sent on.
	Enabled bool
	// EventsOnly says that mast takes the platform's events of the app, and
	// nothing else is done with it: it has no keys and no webhook.
	EventsOnly bool
	// WardKey is a secret key of the app at ward that only reads, sealed, with which
	// "mast user delete" asks who was deleted, and WardKeyHint its end.
	WardKey, WardKeyHint string
	// Revision is that of all settings when the app was changed last.
	Revision               int64
	CreateTime, UpdateTime time.Time
}

// State is what mast does for an app.
type State struct {
	// Served is false for an app that mast does not know. The others are as in
	// App.
	Served, Enabled, EventsOnly bool
}

// Kind is what the holder of a key may do.
type Kind string

const (
	// Read is to sync and evaluate flags and report, in one environment.
	Read Kind = "read"
	// Publish is all that a publisher does, in every environment.
	Publish Kind = "publish"
)

// Prefix is what every key of k starts with.
func (k Kind) Prefix() string {
	if k == Read {
		return "mr_"
	}
	return "mk_"
}

// Key is a key of an app's backends.
type Key struct {
	ID   string
	App  string
	Name string
	Kind Kind
	// Env is the environment of a key to read, and empty for one to publish.
	Env string
	// Digest is the SHA-256 of the key, in hex, and Hint its end.
	Digest, Hint string
	CreateTime   time.Time
	CreatedBy    string
}

// Webhook is where the events of an app are posted, as it is stored: its
// values are those of an [Endpoint].
type Webhook struct {
	App     string
	Enabled bool
	// Revision is that of all settings when the webhook was saved, so that no
	// two saves have the same, not even when it was deleted in between.
	Revision int64
	stored.Values
	// Problem, when not nil, is why Values cannot be read.
	Problem    error
	UpdateTime time.Time
}

// Everything is all that calls are answered with. A webhook that cannot be
// read is there, with its Problem.
type Everything struct {
	Apps     []App
	Keys     []Key
	Webhooks []Webhook
}

// Store keeps the settings. All of its writes happen in a transaction that
// called Touch first.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Touch counts up the revision of all settings and returns it, and keeps
	// others from changing any until the transaction of ctx ends.
	Touch(ctx context.Context) (int64, error)
	// SettingsRevision returns the revision of all settings.
	SettingsRevision(ctx context.Context) (int64, error)
	Everything(ctx context.Context) (Everything, error)

	// Apps lists the apps by ID, and App returns one, false without it.
	Apps(ctx context.Context) ([]App, error)
	App(ctx context.Context, id string) (App, bool, error)
	AddApp(ctx context.Context, a App) error
	SaveApp(ctx context.Context, a App) error
	// DeleteApp deletes an app with its keys and its webhook.
	DeleteApp(ctx context.Context, id string) error
	// AppUsed reports whether anything of the app is stored: flags, events,
	// experiments or a deletion.
	AppUsed(ctx context.Context, id string) (bool, error)

	// Keys lists the keys of an app, the oldest first.
	Keys(ctx context.Context, app string) ([]Key, error)
	// AddKey stores a key, and returns false when there is one with its digest.
	AddKey(ctx context.Context, k Key) (bool, error)
	// DeleteKey deletes a key and returns it, false without it.
	DeleteKey(ctx context.Context, app, id string) (Key, bool, error)

	// Webhook returns that of an app, false without it. SaveWebhook adds it or
	// replaces the one there is.
	Webhook(ctx context.Context, app string) (Webhook, bool, error)
	SaveWebhook(ctx context.Context, w Webhook) error
	DeleteWebhook(ctx context.Context, app string) error
}

// Ward is what the use cases ask of ward.
type Ward interface {
	// Has reports whether ward has an app.
	Has(ctx context.Context, app string) (bool, error)
	// CheckKey reports whether key is one of app's secret keys.
	CheckKey(ctx context.Context, app, key string) (bool, error)
}

// Audit records the changes, in the transaction of ctx.
type Audit interface {
	Record(ctx context.Context, e appflags.AuditEvent) error
	// Last returns who did action last and to what, in any app's log, the
	// latest first.
	Last(ctx context.Context, action string, limit int) ([]Done, error)
}

// Done is an entry of an audit log.
type Done struct {
	App, By string
	Time    time.Time
}

// Service is the use cases.
type Service struct {
	Store   Store
	Secrets stored.Sealer
	// Ward, when nil, is not asked: apps are taken as they are, and none has a
	// key of ward's, which there is no ward to use with.
	Ward Ward
	// Reachable reports whether webhooks may be posted to a host, as far as its
	// name tells, and whether it is an internal one that the configuration
	// lists, which may do without TLS. Nil lets all pass.
	Reachable func(host string) (ok, listed bool)
	// Changed, when set, is called after each committed change.
	Changed func(ctx context.Context)
	Audit   Audit
	// Layers are the outermost writ middleware layers applied to every write
	// command (e.g., otelwrit tracing/metrics and writ.Log).
	Layers []writ.Layer
	// Commit runs each transactional command in a transaction. Nil defaults to
	// writ.Transaction(s.Store).
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	cmdOnce sync.Once
	cmd     commands
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// change runs fn in a transaction in which nobody else changes settings, with
// their new revision, and tells of it once it has committed.
func (s *Service) change(ctx context.Context, fn func(ctx context.Context, revision int64) error) error {
	err := s.Store.Tx(ctx, func(ctx context.Context) error {
		revision, err := s.Store.Touch(ctx)
		if err != nil {
			return err
		}
		return fn(ctx, revision)
	})
	if err == nil && s.Changed != nil {
		s.Changed(ctx)
	}
	return err
}

// The actions and the resources in the audit log.
const (
	ActionCreateApp     = "app.created"
	ActionEnableApp     = "app.enabled"
	ActionDisableApp    = "app.disabled"
	ActionDeleteApp     = "app.deleted"
	ActionEventsOnly    = "app.events_only.on"
	ActionNotEventsOnly = "app.events_only.off"
	ActionSetWardKey    = "app.ward_key.set"
	ActionRemoveWardKey = "app.ward_key.removed"
	ActionCreateKey     = "app.key.created"
	ActionRevokeKey     = "app.key.revoked"
	ActionSaveWebhook   = "app.webhook.saved"
	ActionRotateSecret  = "app.webhook.secret_rotated" //nolint:gosec // The name of an action.
	ActionDeleteWebhook = "app.webhook.deleted"

	resourceApp     = "app"
	resourceKey     = "app_key"
	resourceWebhook = "webhook"
)

func (s *Service) record(ctx context.Context, by appflags.Actor, app, action, resource, id string, attrs map[string]any) error {
	return s.Audit.Record(ctx, appflags.AuditEvent{
		App: app, ActorKind: by.Kind, ActorID: by.ID, Action: action, Resource: resource, ResourceID: id, Outcome: "success", Attrs: attrs,
	})
}
