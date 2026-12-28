package settings

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/fault"
)

// Endpoint is the settings of a webhook.
type Endpoint struct {
	// URL is a secret too: many receivers have a token in their address.
	URL string `toml:"url" secret:"true"`
	// Events are patterns of event types. None is all.
	Events []string `toml:"events"`
	// Secret signs what is posted, and Previous too until PreviousUntil.
	Secret        string    `toml:"secret" secret:"true"`
	Previous      string    `toml:"previous_secret" secret:"true"`
	PreviousUntil time.Time `toml:"previous_until"`
}

// Hail returns e as hail takes it, with the secrets that sign now.
func (e Endpoint) Hail(now time.Time) (hail.Endpoint, error) {
	out := hail.Endpoint{URL: e.URL, Types: e.Events}
	list := []string{e.Secret}
	if e.Previous != "" && now.Before(e.PreviousUntil) {
		list = append(list, e.Previous)
	}
	for _, s := range list {
		secret, err := hail.ParseSecret(s)
		if err != nil {
			return hail.Endpoint{}, errors.New("a signing secret of the webhook is not one")
		}
		out.Secrets = append(out.Secrets, secret)
	}
	return out, nil
}

// Accepts reports whether the webhook takes events of type t.
func (e Endpoint) Accepts(t event.Type) bool { return t.MatchesAny(e.Events) }

// Binding is what the secrets of w are sealed with, beside its other values, so
// that they open nowhere else.
func (w Webhook) Binding() string {
	return stored.Binding("webhook", w.App, strconv.FormatInt(w.Revision, 10))
}

// Open returns the settings of w, or stored.ErrSealed or its Problem.
func (w Webhook) Open(sealer stored.Sealer) (Endpoint, error) {
	if w.Problem != nil {
		return Endpoint{}, w.Problem
	}
	values, err := w.Values.Open(sealer, w.Binding())
	if err != nil {
		return Endpoint{}, err
	}
	var e Endpoint
	if err := stored.Fill(&e, values); err != nil {
		return Endpoint{}, errors.Join(ErrUnreadable, err)
	}
	return e, nil
}

// Shown returns what of w is no secret, as far as it can be read.
func (w Webhook) Shown() Endpoint {
	var e Endpoint
	if w.Problem == nil {
		_ = stored.Fill(&e, w.Plain)
	}
	return e
}

func (w *Webhook) seal(sealer stored.Sealer, e Endpoint) (err error) {
	plain, secrets := stored.Flatten(e)
	w.Problem = nil
	w.Values, err = stored.Seal(sealer, w.Binding(), plain, secrets)
	return err
}

// NewWebhook is a webhook to save.
type NewWebhook struct {
	Enabled bool
	// URL is empty to keep the one there is.
	URL    string
	Events []string
	// Revision is the one that was read, 0 without a webhook before.
	Revision int64
}

// ValidateAddress checks where a webhook is to post to. Its errors do not say
// the address.
func (s *Service) ValidateAddress(address string) error {
	ok, listed := true, false
	u, err := url.Parse(address)
	if err == nil && s.Reachable != nil {
		ok, listed = s.Reachable(u.Hostname())
	}
	switch {
	case err != nil || u.Hostname() == "" || len(address) > 2048 || strings.ContainsFunc(address, func(r rune) bool { return r <= ' ' || r == 0x7f }),
		u.Scheme != "https" && (u.Scheme != "http" || !listed):
		return fault.Invalid("url must be an https address", nil)
	case u.User != nil:
		return fault.Invalid("url must have no user name or password", nil)
	case !ok:
		return fault.Invalid("url leads to an internal network, which mast does not post to unless webhooks.allow_networks lists it, or has an IP address in an unusual form", nil)
	}
	return nil
}

// ValidateEvents checks patterns of event types.
func ValidateEvents(patterns []string) error {
	for _, pattern := range patterns {
		if !slices.ContainsFunc(event.Types, func(t event.Type) bool { return t.Matches(pattern) }) {
			return fault.Invalid("event_types has one that matches no event of mast's", nil)
		}
	}
	return nil
}

// SaveWebhook is the command input for creating or updating an app's webhook.
type SaveWebhook struct {
	By      appflags.Actor
	App     string
	Webhook NewWebhook
}

type saveWebhookHandler struct{ s *Service }

func (h saveWebhookHandler) prepare(_ context.Context, c SaveWebhook) (SaveWebhook, error) {
	w := c.Webhook
	w.URL = strings.TrimSpace(w.URL)
	events := []string{}
	for _, x := range w.Events {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(events, x) {
			events = append(events, x)
		}
	}
	w.Events = events
	if err := ValidateEvents(w.Events); err != nil {
		return c, err
	}
	if w.URL != "" {
		if err := h.s.ValidateAddress(w.URL); err != nil {
			return c, err
		}
	}
	c.Webhook = w
	return c, nil
}

func (h saveWebhookHandler) Handle(ctx context.Context, c SaveWebhook) (string, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return "", err
	}
	w := c.Webhook
	a, err := h.s.app(ctx, c.App)
	if err == nil && a.EventsOnly {
		err = errEventsOnly
	}
	if err != nil {
		return "", err
	}
	have, there, err := h.s.Store.Webhook(ctx, c.App)
	if err != nil {
		return "", err
	}
	if have.Revision != w.Revision {
		return "", fault.Conflict("somebody changed the webhook meanwhile: look at it again")
	}
	old, err := Endpoint{}, error(nil)
	if there {
		old, err = have.Open(h.s.Secrets)
	}
	if w.URL == "" {
		if old.URL == "" {
			return "", fault.Invalid("url must be an https address: there is none to keep", nil)
		}
		w.URL = old.URL
	}
	next := Endpoint{URL: w.URL, Events: w.Events}
	var made string
	if there && err == nil && old.URL == next.URL && old.Secret != "" {
		next.Secret = old.Secret
		if h.s.now().Before(old.PreviousUntil) {
			next.Previous, next.PreviousUntil = old.Previous, old.PreviousUntil
		}
	} else {
		made = hail.NewSecret().Encode()
		next.Secret = made
	}
	var fields []string
	for _, f := range []struct {
		name string
		same bool
	}{
		{"enabled", there && have.Enabled == w.Enabled},
		{"url", old.URL == next.URL},
		{"event_types", there && err == nil && slices.Equal(old.Events, next.Events)},
		{"secret", made == ""},
	} {
		if !f.same {
			fields = append(fields, f.name)
		}
	}
	if len(fields) == 0 {
		return "", nil
	}
	if err := h.s.PutWebhook(ctx, c.By, Webhook{App: c.App, Enabled: w.Enabled}, next, revision, ActionSaveWebhook, map[string]any{"fields": strings.Join(fields, ", "), "enabled": w.Enabled}); err != nil {
		return "", err
	}
	return made, nil
}

// SaveWebhook sets up the webhook of an app, or changes it. It returns the
// signing secret when it made one: for a new webhook, for one whose address
// changed, since the secret is not for whoever is there now, and for one whose
// secret cannot be opened any more.
func (s *Service) SaveWebhook(ctx context.Context, by appflags.Actor, app string, w NewWebhook) (made string, err error) {
	return s.commands().saveWebhook.Handle(ctx, SaveWebhook{By: by, App: app, Webhook: w})
}

// PutWebhook stores e as the webhook w at a revision, in the transaction of
// ctx.
func (s *Service) PutWebhook(ctx context.Context, by appflags.Actor, w Webhook, e Endpoint, revision int64, action string, attrs map[string]any) error {
	w.Revision, w.UpdateTime = revision, s.now()
	if err := w.seal(s.Secrets, e); err != nil {
		return err
	}
	if err := s.Store.SaveWebhook(ctx, w); err != nil {
		return err
	}
	return s.record(ctx, by, w.App, action, resourceWebhook, w.App, attrs)
}

// RotateSecret is the command input for rotating a webhook's signing secret.
type RotateSecret struct {
	By      appflags.Actor
	App     string
	Overlap time.Duration
}

// Validate checks that the overlap duration is within [0, MaxOverlap].
func (c RotateSecret) Validate() error {
	if c.Overlap < 0 || c.Overlap > MaxOverlap {
		return fault.Invalid("overlap_hours must be 0 to 168", nil)
	}
	return nil
}

type rotateSecretHandler struct{ s *Service }

func (h rotateSecretHandler) Handle(ctx context.Context, c RotateSecret) (string, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return "", err
	}
	have, there, err := h.s.Store.Webhook(ctx, c.App)
	if err != nil {
		return "", err
	}
	if !there {
		return "", fault.NotFound("the app has no webhook")
	}
	e, err := have.Open(h.s.Secrets)
	if err != nil {
		// Its address may have been changed in the database: the operator
		// has to see and save it.
		return "", fault.Precondition("the stored settings of the webhook cannot be used: save them again, which makes a new secret")
	}
	made := hail.NewSecret().Encode()
	if e.Previous, e.PreviousUntil = "", (time.Time{}); c.Overlap > 0 {
		e.Previous, e.PreviousUntil = e.Secret, h.s.now().Add(c.Overlap).Truncate(time.Second)
	}
	e.Secret = made
	if err := h.s.PutWebhook(ctx, c.By, have, e, revision, ActionRotateSecret, map[string]any{"overlap_hours": int(c.Overlap / time.Hour)}); err != nil {
		return "", err
	}
	return made, nil
}

// RotateSecret makes a new signing secret, beside which the one before signs
// for overlap.
func (s *Service) RotateSecret(ctx context.Context, by appflags.Actor, app string, overlap time.Duration) (string, error) {
	return s.commands().rotateSecret.Handle(ctx, RotateSecret{By: by, App: app, Overlap: overlap})
}

// DeleteWebhook is the command input for removing an app's webhook.
type DeleteWebhook struct {
	By  appflags.Actor
	App string
}

type deleteWebhookHandler struct{ s *Service }

func (h deleteWebhookHandler) Handle(ctx context.Context, c DeleteWebhook) (struct{}, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return struct{}{}, err
	}
	switch _, there, err := h.s.Store.Webhook(ctx, c.App); {
	case err != nil:
		return struct{}{}, err
	case !there:
		return struct{}{}, fault.NotFound("the app has no webhook")
	}
	if err := h.s.Store.DeleteWebhook(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.By, c.App, ActionDeleteWebhook, resourceWebhook, c.App, nil)
}

// DeleteWebhook deletes the webhook of an app.
func (s *Service) DeleteWebhook(ctx context.Context, by appflags.Actor, app string) error {
	_, err := s.commands().deleteWebhook.Handle(ctx, DeleteWebhook{By: by, App: app})
	return err
}
