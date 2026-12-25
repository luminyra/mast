package mast

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/errs"
	"github.com/luminyra/ioc"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
)

// What a configuration file held before the apps moved to the database. Only
// mast import reads it.

type legacyConfig struct {
	Apps []legacyApp `toml:"apps"`
	Ward struct {
		SecretKeys map[string]string `toml:"secret_keys"`
	} `toml:"ward"`
}

type legacyApp struct {
	ID       string              `toml:"id"`
	Keys     []string            `toml:"keys"`
	ReadKeys map[string][]string `toml:"read_keys"`
	Webhook  *legacyWebhook      `toml:"webhook"`
}

type legacyWebhook struct {
	URL    string   `toml:"url"`
	Secret string   `toml:"secret"`
	Events []string `toml:"events"`
}

// readLegacy reads what moved out of a configuration file, whose other
// settings are none of its business. private says that the file let webhooks
// reach internal networks.
func readLegacy(path string) (cfg legacyConfig, private bool, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // The operator names the file.
	if err != nil {
		return cfg, false, err
	}
	// The errors of toml name settings, and a key may be where a name belongs.
	broken := func(err error) error {
		return fmt.Errorf("%s: %s", path, misplacedKey.ReplaceAllString(err.Error(), "$1…"))
	}
	var all map[string]any
	if err := toml.Unmarshal(data, &all); err != nil {
		return cfg, false, broken(err)
	}
	if w, ok := all["webhooks"].(map[string]any); ok {
		private, _ = w["allow_private_networks"].(bool)
	}
	moved := map[string]any{}
	if all["apps"] != nil {
		moved["apps"] = all["apps"]
	}
	if w, _ := all["ward"].(map[string]any); w["secret_keys"] != nil {
		moved["ward"] = map[string]any{"secret_keys": w["secret_keys"]}
	}
	if data, err = toml.Marshal(moved); err != nil {
		return cfg, false, broken(err)
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, false, broken(err)
	}
	if len(cfg.Apps) == 0 {
		return cfg, false, fmt.Errorf("%s has no [[apps]]: there is nothing to import", path)
	}
	return cfg, private, nil
}

// movedApp is an app as it goes into the database.
type movedApp struct {
	id, wardKey string
	keys        []movedKey
	webhook     *settings.Endpoint
	eventsOnly  bool
	fullWardKey bool // which is left out
	short       int  // keys that are easier to guess than those mast makes
}

type movedKey struct {
	settings.NewKey
	secret string
}

// move turns the old configuration into what the database holds. Every problem
// is reported, without a secret.
func (c legacyConfig) move(s *settings.Service, eventsOnly []string) ([]movedApp, error) {
	var problems []error
	check := func(at string, err error) {
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %s", at, public(err)))
		}
	}
	seen, used := map[string]bool{}, map[string]bool{}
	var out []movedApp
	for i, a := range c.Apps {
		field := at("apps", i)
		check(field+".id", settings.ValidateApp(a.ID))
		if seen[a.ID] {
			check(field+".id", errors.New("is listed twice"))
		}
		seen[a.ID] = true
		x := movedApp{id: a.ID, wardKey: c.Ward.SecretKeys[a.ID], eventsOnly: slices.Contains(eventsOnly, a.ID)}
		if x.eventsOnly && (len(a.Keys) > 0 || len(a.ReadKeys) > 0 || a.Webhook != nil) {
			check(field, errors.New("has keys or a webhook, which one of -events-only cannot have"))
		}
		if x.fullWardKey = strings.HasPrefix(x.wardKey, "sk_"); x.fullWardKey {
			x.wardKey = ""
		}
		if x.wardKey != "" {
			check("ward.secret_keys."+a.ID, settings.ValidateWardKey(x.wardKey))
			if s.Ward == nil {
				check("ward.secret_keys."+a.ID, errors.New("needs auth.issuer or ward.origin in the new configuration"))
			}
		}
		add := func(kind settings.Kind, name, env string, list []string) {
			for j, k := range list {
				where := at(field+"."+name, j)
				err := settings.ValidateSecret(kind, k)
				if err != nil && kind == settings.Publish && strings.HasPrefix(k, "mk_") && len(k) > 3 {
					x.short++ // which mast took until now.
					err = nil
				}
				check(where, err)
				if used[k] {
					check(where, errors.New("is used twice"))
				}
				used[k] = true
				x.keys = append(x.keys, movedKey{settings.NewKey{Name: at(name, j), Kind: kind, Env: env}, k})
			}
		}
		add(settings.Publish, "keys", "", a.Keys)
		for _, env := range slices.Sorted(maps.Keys(a.ReadKeys)) {
			if domain.ValidateEnv(env) != nil {
				// The name is not told: it may be a key in the wrong place.
				check(field+".read_keys", errors.New("must be by environment, each of 1 to 64 lowercase letters, digits, - and _"))
				continue
			}
			add(settings.Read, "read_keys."+env, env, a.ReadKeys[env])
		}
		if len(x.keys) > settings.MaxKeys {
			check(field, fmt.Errorf("has more than %d keys", settings.MaxKeys))
		}
		if w := a.Webhook; w != nil && w.URL != "" {
			x.webhook = &settings.Endpoint{URL: w.URL, Events: w.Events, Secret: w.Secret}
			check(field+".webhook", s.ValidateAddress(w.URL))
			check(field+".webhook.events", settings.ValidateEvents(w.Events))
			_, err := x.webhook.Hail(x.webhook.PreviousUntil)
			check(field+".webhook.secret", err)
		}
		out = append(out, x)
	}
	for _, app := range eventsOnly {
		if !seen[app] {
			check("-events-only", errors.New("names an app that is not in apps"))
		}
	}
	for _, app := range slices.Sorted(maps.Keys(c.Ward.SecretKeys)) {
		if !seen[app] {
			check("ward.secret_keys", errors.New("names an app that is not in apps"))
		}
	}
	return out, errors.Join(problems...)
}

// public returns the message of err for people.
func public(err error) string {
	if message, ok := errs.Public.Outer(err); ok {
		return message
	}
	return err.Error()
}

// describe says what is moved, without a secret.
func (a movedApp) describe(out io.Writer) {
	publish, envs := 0, map[string]int{}
	for _, k := range a.keys {
		if k.Kind == settings.Publish {
			publish++
		} else {
			envs[k.Env]++
		}
	}
	var read []string
	for _, env := range slices.Sorted(maps.Keys(envs)) {
		read = append(read, fmt.Sprintf("%d of %s", envs[env], env))
	}
	yes := map[bool]string{true: "yes", false: "none"}
	_, _ = fmt.Fprintf(out, "app %s\n  keys        %d to publish; to read: %s\n  webhook     %s\n  ward key    %s\n",
		a.id, publish, strings.Join(append(read, map[bool][]string{true: {"none"}}[len(read) == 0]...), ", "), yes[a.webhook != nil], yes[a.wardKey != ""])
	if a.eventsOnly {
		_, _ = fmt.Fprintln(out, "  events only yes")
	}
	if a.fullWardKey {
		_, _ = fmt.Fprintln(out, "  note        its key at ward, sk_, is left out, since it can change users: enter one that only reads, rk_, in the console")
	}
	if a.short > 0 {
		_, _ = fmt.Fprintf(out, "  note        %d keys are shorter than those that mast makes, or have other characters: replace them in the console\n", a.short)
	}
}

const importUsage = "usage: mast import OLD.toml [-yes] [-events-only APP,...] [-config mast.toml]"

// Import moves the apps of an old configuration file, with their keys and
// webhooks, into the database that the new one names, once. Without yes it says
// what it would move and writes nothing. Of the apps that -events-only names
// mast only takes the platform's events from then on. args are what follows "mast import".
func Import(ctx context.Context, args []string, o Options, stdout io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return srv.UsageError(errors.New(importUsage))
	}
	path, yes := args[0], false
	var rest, eventsOnly []string
	for args = args[1:]; len(args) > 0; args = args[1:] {
		name, value, given := strings.Cut(strings.TrimPrefix(args[0], "-"), "=")
		switch name {
		case "-yes", "yes":
			yes = true
		case "-events-only", "events-only":
			if !given {
				if len(args) < 2 {
					return srv.UsageError(errors.New(importUsage))
				}
				args = args[1:]
				value = args[0]
			}
			eventsOnly = strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' })
		default:
			rest = append(rest, args[0])
		}
	}
	old, private, err := readLegacy(path)
	if err != nil {
		return srv.UsageError(fmt.Errorf("mast import: %w", err))
	}
	err = assemble(ctx, rest, o, func(c *ioc.Container) error {
		service, err := c.Resolve[*settings.Service]()
		if err != nil {
			return err
		}
		apps, err := old.move(service, eventsOnly)
		if err != nil {
			return srv.UsageError(err)
		}
		for _, a := range apps {
			a.describe(stdout)
		}
		if private {
			_, _ = fmt.Fprintln(stdout, "note: webhooks.allow_private_networks is gone; list the networks that webhooks may reach in webhooks.allow_networks")
		}
		db, err := c.Resolve[*cask.DB]()
		if err != nil {
			return err
		}
		store := persistence.NewSettingsStore(db)
		if !yes {
			have, err := store.Apps(ctx)
			if err != nil {
				return fmt.Errorf("read the apps in the database, which must have this version's tables: %w", err)
			}
			if err := absent(have, apps); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(stdout, "nothing was written; run this again with -yes to import")
			return nil
		}
		audit, err := c.Resolve[*wake.SQL]()
		if err != nil {
			return err
		}
		if err := errors.Join(db.Migrate(ctx, migrations.FS), audit.CreateTables(ctx)); err != nil {
			return err
		}
		if err := store.Tx(ctx, func(ctx context.Context) error {
			revision, err := store.Touch(ctx)
			if err != nil {
				return err
			}
			have, err := store.Apps(ctx)
			if err != nil {
				return err
			}
			if err := absent(have, apps); err != nil {
				return err
			}
			for _, a := range apps {
				if err := a.store(ctx, service, revision); err != nil {
					return fmt.Errorf("app %s: %w", a.id, err)
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("nothing was written: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "imported %d apps\n", len(apps))
		return nil
	})
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return fmt.Errorf("mast import: %w", err)
	}
	return err
}

func absent(have []settings.App, apps []movedApp) error {
	for _, a := range apps {
		if slices.ContainsFunc(have, func(x settings.App) bool { return x.ID == a.id }) {
			return srv.UsageError(fmt.Errorf("the database has the app %s already; an import is done once, and changes are made in the console", a.id))
		}
	}
	return nil
}

// store writes a in the transaction of ctx.
func (a movedApp) store(ctx context.Context, s *settings.Service, revision int64) error {
	by := appflags.Actor{Kind: "system", ID: "import"}
	app := settings.App{ID: a.id, Enabled: true, EventsOnly: a.eventsOnly}
	if err := app.SealWardKey(s.Secrets, a.wardKey); err != nil {
		return err
	}
	if err := s.AddApp(ctx, by, app, revision); err != nil {
		return err
	}
	for _, k := range a.keys {
		if _, err := s.AddKey(ctx, by, a.id, k.NewKey, k.secret); err != nil {
			return fmt.Errorf("%s: %w", k.Name, err)
		}
	}
	if a.webhook == nil {
		return nil
	}
	return s.PutWebhook(ctx, by, settings.Webhook{App: a.id, Enabled: true}, *a.webhook, revision, settings.ActionSaveWebhook,
		map[string]any{"fields": "enabled, url, event_types, secret", "enabled": true})
}

// Keygen prints a new key for [secrets].
func Keygen(stdout io.Writer) error {
	_, err := fmt.Fprintln(stdout, safe.GenerateKey())
	return err
}
