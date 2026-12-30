package mast

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/luminyra/ioc"
	"github.com/luminyra/mast/internal/adapter/audit"
	"github.com/luminyra/mast/internal/adapter/live"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
)

// registerSettings adds what the apps need: the use cases that change them in
// the database, the settings in use, and who their users are.
func registerSettings(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*safe.Keyring, error) {
		keys, err := c.Need[Config]().keyring()
		return keys, srv.UsageError(err)
	})
	c.Provide(func(c *ioc.Container) (*live.Settings, error) {
		return live.New(c.Need[*persistence.SettingsStore](), c.Need[*safe.Keyring](), c.Need[*slog.Logger](), nil), nil
	})
	c.Provide(func(c *ioc.Container) (*outbound.Networks, error) {
		n, err := outbound.NewNetworks(c.Need[Config]().Webhooks.AllowNetworks)
		if err != nil {
			return nil, srv.UsageError(fmt.Errorf("webhooks.allow_networks: %w", err))
		}
		return n, nil
	})
	c.Provide(func(c *ioc.Container) (*settings.Service, error) {
		s := &settings.Service{
			Store: c.Need[*persistence.SettingsStore](), Secrets: c.Need[*safe.Keyring](), Reachable: c.Need[*outbound.Networks]().Reachable,
			Changed: c.Need[*live.Settings]().Changed, Audit: audit.Wake{R: c.Need[*wake.Recorder]()}, Layers: commandLayers(c),
		}
		if origin := c.Need[Config]().wardOrigin(); origin != "" {
			w := &apps.Directory{URL: origin}
			if id := c.Need[membership]().identity; id != nil {
				w.Client = id.HTTPClient("ward")
			}
			s.Ward = w
		}
		return s, nil
	})
	c.Provide(func(c *ioc.Container) (rpc.Verifier, error) {
		cfg := c.Need[Config]()
		if cfg.Auth.Issuer == "" && cfg.Auth.JWKSURL == "" {
			return nil, nil
		}
		config := verifierConfig(c)
		// Now, for a mistake in the configuration to be told at the start.
		try := config
		try.Apps = []string{"any"}
		if _, err := wardsdk.NewVerifier(try); err != nil {
			return nil, srv.UsageError(fmt.Errorf("auth: %w", err))
		}
		return rpc.Users(c.Need[*live.Settings](), cfg.Auth.ConsoleApp, config, c.Need[*slog.Logger]()), nil
	})
	c.Provide(func(c *ioc.Container) (consoleVerifier, error) {
		cfg := c.Need[Config]()
		if c.Need[rpc.Verifier]() == nil || cfg.Auth.ConsoleApp == "" {
			return consoleVerifier{}, nil
		}
		v, err := rpc.ConsoleUsers(cfg.Auth.ConsoleApp, verifierConfig(c))
		if err != nil {
			return consoleVerifier{}, srv.UsageError(fmt.Errorf("auth: %w", err))
		}
		return consoleVerifier{v}, nil
	})
}

// consoleVerifier checks the access tokens of the console's users. It has none
// without a console.
type consoleVerifier struct{ rpc.Verifier }

// verifierConfig is how the tokens of ward's users are checked, and what a
// gateway signed, but for the apps.
func verifierConfig(c *ioc.Container) wardsdk.VerifierConfig {
	cfg := c.Need[Config]()
	jwks := cfg.Auth.JWKS
	if id := c.Need[membership]().identity; id != nil {
		jwks.Client = id.HTTPClient("ward")
	}
	return wardsdk.VerifierConfig{
		Issuer:         cfg.Auth.Issuer,
		JWKSURL:        cfg.Auth.JWKSURL,
		JWKS:           jwks,
		Leeway:         cfg.Auth.Leeway,
		GatewaySecrets: cfg.Auth.GatewaySecrets,
	}
}

// wardOrigin is where mast asks ward over HTTP, empty without ward.
func (c Config) wardOrigin() string { return cmp.Or(c.Ward.Origin, c.Auth.Issuer) }

// loadSettings seals again what an earlier key sealed, and reads the settings
// for the first time.
func loadSettings(ctx context.Context, store *persistence.SettingsStore, keys *safe.Keyring, use *live.Settings, logger *slog.Logger) error {
	sealed, lost, err := store.Reseal(ctx, keys)
	switch {
	case err != nil:
		return err
	case lost > 0:
		logger.ErrorContext(ctx, "stored secrets cannot be opened with the keys of [secrets]; put the key that sealed them in secrets.previous, or enter them again in the console",
			slog.Int("count", lost))
	default:
		logger.InfoContext(ctx, "every stored secret is sealed with the current key")
	}
	if sealed > 0 {
		logger.InfoContext(ctx, "sealed the stored secrets with the current key", slog.Int("count", sealed))
	}
	return use.Refresh(ctx)
}
