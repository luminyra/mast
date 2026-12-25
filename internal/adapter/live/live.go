// Package live keeps the apps, their keys and their webhooks in memory. Calls
// are answered with nothing else: not with the database, and not with what an
// operator is changing.
//
// Each replica asks once a second whether the settings have changed, and then
// reads them all. When it cannot, it goes on with those that it has. A webhook
// that cannot be used, because its secret was sealed with a key that is gone or
// something beside it was changed by hand, keeps going as it did before, while
// all else moves on.
package live

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/application/settings"
)

// Source is where the settings are, as *persistence.SettingsStore.
type Source interface {
	SettingsRevision(ctx context.Context) (int64, error)
	Everything(ctx context.Context) (settings.Everything, error)
}

// Settings are the settings in use. Its methods are safe for concurrent use.
type Settings struct {
	*stored.Follower[snapshot]

	secrets stored.Sealer
	logger  *slog.Logger
	now     func() time.Time
}

// snapshot is the settings as of a revision. It does not change.
type snapshot struct {
	apps map[string]app
	ids  []string
	keys map[string]settings.Key // by digest
	envs map[string][]string     // of an app's keys, by app
}

type app struct {
	settings.State
	webhook *webhook // nil without one, or with one that is turned off
}

type webhook struct {
	stored   settings.Webhook
	endpoint settings.Endpoint
	usable   bool
	// problem is why what is stored is not in use.
	problem error
}

// errUnusable has the events of a webhook wait.
var errUnusable = errors.New("the stored settings of the webhook cannot be used")

// New returns settings without an app. Call Refresh before anything is served,
// and Run while mast serves. A nil now is time.Now.
func New(source Source, secrets stored.Sealer, logger *slog.Logger, now func() time.Time) *Settings {
	s := &Settings{secrets: secrets, logger: cmp.Or(logger, slog.Default()), now: now}
	if now == nil {
		s.now = time.Now
	}
	s.Follower = &stored.Follower[snapshot]{Revision: source.SettingsRevision, Logger: s.logger,
		Load: func(ctx context.Context, old *snapshot) (*snapshot, error) {
			all, err := source.Everything(ctx)
			if err != nil {
				return nil, err
			}
			next := s.next(ctx, old, all)
			s.logger.InfoContext(ctx, "settings in use", slog.Any("apps", next.ids))
			return next, nil
		}}
	return s
}

var none = &snapshot{}

func (s *Settings) current() *snapshot { return cmp.Or(s.Get(), none) }

func (s *Settings) next(ctx context.Context, old *snapshot, all settings.Everything) *snapshot {
	old = cmp.Or(old, none)
	next := &snapshot{apps: map[string]app{}, keys: map[string]settings.Key{}, envs: map[string][]string{}}
	for _, a := range all.Apps {
		next.apps[a.ID] = app{Served: true, Enabled: a.Enabled, EventsOnly: a.EventsOnly}
		next.ids = append(next.ids, a.ID)
	}
	for _, k := range all.Keys {
		next.keys[k.Digest] = k
		if k.Env != "" {
			next.envs[k.App] = append(next.envs[k.App], k.Env)
		}
	}
	for _, w := range all.Webhooks {
		if a, ok := next.apps[w.App]; ok && w.Enabled {
			a.webhook = s.open(ctx, w, old.apps[w.App].webhook)
			next.apps[w.App] = a
		}
	}
	return next
}

// open returns a webhook ready to use, or as it was before when it cannot be
// used as it is stored.
func (s *Settings) open(ctx context.Context, w settings.Webhook, before *webhook) *webhook {
	e, err := w.Open(s.secrets)
	if err == nil {
		_, err = e.Hail(s.now())
	}
	if err == nil {
		return &webhook{stored: w, endpoint: e, usable: true}
	}
	log := s.logger.With(slog.String("app", w.App), slog.Any("error", err))
	if before != nil && before.usable {
		log.ErrorContext(ctx, "the settings of a webhook cannot be used; those from before stay in use")
		return &webhook{stored: w, endpoint: before.endpoint, usable: true, problem: err}
	}
	log.ErrorContext(ctx, "the settings of a webhook cannot be used; its events wait")
	return &webhook{stored: w, problem: err}
}

// App returns what mast does for an app.
func (s *Settings) App(id string) settings.State { return s.current().apps[id].State }

// IDs lists the apps, those turned off among them. Do not change it.
func (s *Settings) IDs() []string { return s.current().ids }

// Key returns the key that has a digest, also when its app is turned off.
func (s *Settings) Key(digest string) (settings.Key, bool) {
	k, ok := s.current().keys[digest]
	return k, ok
}

// KeyEnvs lists the environments that an app has keys for.
func (s *Settings) KeyEnvs(app string) []string { return s.current().envs[app] }

// WebhookProblem says why the webhook of an app is not in use as it is stored,
// nil when it is, and when it is turned off.
func (s *Settings) WebhookProblem(app string) error {
	if w := s.current().apps[app].webhook; w != nil {
		return w.problem
	}
	return nil
}

// Accepts reports whether the webhook of an app takes events of type t.
func (s *Settings) Accepts(app string, t event.Type) bool {
	a := s.current().apps[app]
	switch {
	case !a.Enabled || a.webhook == nil:
		return false
	case !a.webhook.usable:
		return true // Which it takes is not certain; it gets those that it does.
	}
	return a.webhook.endpoint.Accepts(t)
}

// Resolve returns where the events of an app are posted, or
// hail.ErrNoEndpoint, which drops them. With any other error they wait.
func (s *Settings) Resolve(_ context.Context, app string) (hail.Endpoint, error) {
	a := s.current().apps[app]
	switch {
	case !a.Enabled || a.webhook == nil:
		return hail.Endpoint{}, hail.ErrNoEndpoint
	case !a.webhook.usable:
		return hail.Endpoint{}, errUnusable
	}
	return a.webhook.endpoint.Hail(s.now())
}
