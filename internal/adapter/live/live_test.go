package live_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	"github.com/luminyra/mast/internal/adapter/live"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/seal/safe"
)

// source is a store that can be away.
type source struct {
	*memory.Settings
	away bool
}

func (s *source) SettingsRevision(ctx context.Context) (int64, error) {
	if s.away {
		return 0, errors.New("the database is away")
	}
	return s.Settings.SettingsRevision(ctx)
}

func keyring(t *testing.T) *safe.Keyring {
	t.Helper()
	key, err := safe.ParseKey(safe.GenerateKey())
	if err != nil {
		t.Fatal(err)
	}
	ring, err := safe.NewKeyring(safe.Key{ID: "1", Secret: key})
	if err != nil {
		t.Fatal(err)
	}
	return ring
}

type fixture struct {
	t      *testing.T
	store  *source
	use    *live.Settings
	secret string
}

// setUp has the apps shop and blog, each with a key and a webhook.
func setUp(t *testing.T, ring *safe.Keyring) *fixture {
	t.Helper()
	f := &fixture{t: t, store: &source{Settings: memory.NewSettings()}, secret: hail.NewSecret().Encode()}
	f.use = live.New(f.store, ring, slog.New(slog.DiscardHandler), nil)
	for _, app := range []string{"shop", "blog"} {
		if err := f.store.AddApp(t.Context(), settings.App{ID: app, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.AddKey(t.Context(), settings.Key{ID: app, App: app, Kind: settings.Publish, Digest: settings.Digest("mk_" + app)}); err != nil {
			t.Fatal(err)
		}
		s := settings.Service{Store: f.store, Secrets: ring, Audit: noAudit{}}
		if err := s.PutWebhook(t.Context(), by, settings.Webhook{App: app, Enabled: true}, settings.Endpoint{URL: "https://" + app + ".example.com", Secret: f.secret}, 7, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// change changes the webhook of an app as somebody would by hand, and has it
// looked at.
func (f *fixture) change(app string, fn func(w *settings.Webhook)) {
	f.t.Helper()
	w, _, _ := f.store.Webhook(f.t.Context(), app)
	fn(&w)
	_ = f.store.SaveWebhook(f.t.Context(), w)
	f.look()
}

func (f *fixture) look() {
	f.t.Helper()
	_, _ = f.store.Touch(f.t.Context())
	if err := f.use.Refresh(f.t.Context()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) key(key string) bool {
	_, ok := f.use.Key(settings.Digest(key))
	return ok
}

// A webhook that cannot be used holds up nothing else: not the revoking of a
// key, not turning another app off, and not the start.
func TestABrokenWebhookIsKeptApart(t *testing.T) {
	for name, spoil := range map[string]func(w *settings.Webhook){
		"no JSON":         func(w *settings.Webhook) { w.Problem = settings.ErrUnreadable },
		"another address": func(w *settings.Webhook) { w.Plain = map[string]string{"url": "https://evil.example.com"} },
		"another setting": func(w *settings.Webhook) { w.Plain = map[string]string{"url": w.Plain["url"], "color": "red"} },
		"another version": func(w *settings.Webhook) { w.Revision++ },
		"no secret":       func(w *settings.Webhook) { w.Sealed = "" },
	} {
		ring := keyring(t)
		f := setUp(t, ring)
		f.look()
		f.change("shop", spoil)
		if ep, err := f.use.Resolve(t.Context(), "shop"); err != nil || ep.URL != "https://shop.example.com" || f.use.WebhookProblem("shop") == nil {
			t.Errorf("%s: %+v, %v, want the one from before", name, ep, err)
		}
		if _, _, err := f.store.DeleteKey(t.Context(), "blog", "blog"); err != nil {
			t.Fatal(err)
		}
		_ = f.store.SaveApp(t.Context(), settings.App{ID: "blog"})
		f.look()
		if on, served := f.use.App("blog"); on || !served || f.key("mk_blog") || !f.key("mk_shop") {
			t.Errorf("%s: blog is on %v, served %v, or a key is wrong", name, on, served)
		}

		// After a start there is none from before: its events wait.
		fresh := live.New(f.store, ring, slog.New(slog.DiscardHandler), nil)
		if err := fresh.Refresh(t.Context()); err != nil {
			t.Fatalf("%s: does not start: %v", name, err)
		}
		if _, err := fresh.Resolve(t.Context(), "shop"); err == nil || errors.Is(err, hail.ErrNoEndpoint) || !fresh.Accepts("shop", event.FlagKilled) {
			t.Errorf("%s: %v, want its events to wait", name, err)
		}
	}
}

// Without the database, all goes on as it was, for every app.
func TestTheDatabaseIsAway(t *testing.T) {
	f := setUp(t, keyring(t))
	f.look()
	f.store.away = true
	_ = f.store.SaveApp(t.Context(), settings.App{ID: "shop"})
	f.use.Changed(t.Context())
	if on, _ := f.use.App("shop"); !on || !f.key("mk_shop") {
		t.Error("shop is gone with the database")
	}
	f.store.away = false
	_, _ = f.store.Touch(t.Context())
	f.use.Changed(t.Context())
	if on, _ := f.use.App("shop"); on {
		t.Error("the change was not taken once the database was back")
	}
}

// The secret from before signs until its time, though nothing is loaded then.
func TestThePreviousSecretEnds(t *testing.T) {
	now := time.Now()
	e := settings.Endpoint{URL: "https://shop.example.com", Secret: hail.NewSecret().Encode(), Previous: hail.NewSecret().Encode(), PreviousUntil: now.Add(time.Hour)}
	for after, want := range map[time.Duration]int{0: 2, 59 * time.Minute: 2, time.Hour: 1} {
		if ep, err := e.Hail(now.Add(after)); err != nil || len(ep.Secrets) != want {
			t.Errorf("after %s: %d secrets, %v, want %d", after, len(ep.Secrets), err, want)
		}
	}
	e.Secret = "hunter2"
	if _, err := e.Hail(now); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a secret that is none = %v", err)
	}
}
