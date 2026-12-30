package mast

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/adapter/ids"
	"github.com/luminyra/mast/internal/adapter/live"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	"github.com/luminyra/mast/internal/adapter/persistence/migrations"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/port/console"
	"github.com/luminyra/mast/internal/port/edge"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/oteltrans"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"github.com/nats-io/nats.go/jetstream"
)

// Service is the assembled mast process managed by srv.App.
type Service struct {
	lifecycle *srv.App
	logger    *slog.Logger
}

// Watch subscribes to config changes and logs restart-required updates.
func (s *Service) Watch(live *conf.Live[Config]) {
	live.OnError(func(err error) {
		if errors.Is(err, conf.ErrRestart) {
			s.logger.Warn("configuration change takes effect after a restart", slog.Any("error", err))
			return
		}
		s.logger.Error("configuration not reloaded; keeping previous", slog.Any("error", err))
	})
	s.lifecycle.Add(srv.Worker("config", live.Run))
}

// Run serves until ctx is canceled, then drains and shuts down cleanly.
func (s *Service) Run(ctx context.Context) error { return s.lifecycle.Run(ctx) }

func registerService(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*Service, error) {
		cfg, logger, db := c.Need[Config](), c.Need[*slog.Logger](), c.Need[*cask.DB]()
		life := cfg.Lifecycle
		life.Logger = logger
		announcer := c.Need[membership]().announcer
		if announcer != nil && life.WithdrawTimeout == 0 {
			life.WithdrawTimeout = cmp.Or(cfg.Discovery.Announce.Timeout, 5*time.Second)
		}
		lifecycle, err := srv.New(life)
		if err != nil {
			return nil, srv.UsageError(err)
		}
		lifecycle.Check("postgres", db.Ping)
		s := &Service{lifecycle: lifecycle, logger: logger}

		addrs := map[string]func() net.Addr{}
		if !cfg.Internal.Disabled {
			routes := map[string]http.Handler{
				"GET /metrics": c.Need[*telemetry.Instruments]().PrometheusHandler(),
			}
			internal := lifecycle.InternalServer(cfg.Internal.Addr, routes)
			addrs["internal"] = internal.Addr
			lifecycle.Add(srv.Serve("internal", internal))
		}

		server, err := newServer(c, lifecycle)
		if err != nil {
			return nil, err
		}
		addrs["http"], addrs["grpc"] = server.HTTPAddr, server.GRPCAddr

		dispatcher, err := newDispatcher(c)
		if err != nil {
			return nil, err
		}
		wakeStore := c.Need[*wake.SQL]()
		eventsSvc := c.Need[*appevents.Service]()
		counters := c.Need[*resil.SQLCounterStore]()
		queue, box := c.Need[*hail.Queue](), c.Need[*outbox.Outbox]()
		node := c.Need[*ids.Node]()
		use, store, keys := c.Need[*live.Settings](), c.Need[*persistence.SettingsStore](), c.Need[*safe.Keyring]()

		lifecycle.Add(
			srv.Hook("migrations", func(ctx context.Context) error {
				if err := db.Migrate(ctx, migrations.FS); err != nil {
					return err
				}
				if err := wakeStore.CreateTables(ctx); err != nil {
					return err
				}
				if err := queue.CreateTables(ctx); err != nil {
					return err
				}
				if err := counters.CreateTable(ctx); err != nil {
					return err
				}
				for _, stmt := range box.Schema() {
					if _, err := db.Exec(ctx, stmt); err != nil {
						return fmt.Errorf("events outbox: %w", err)
					}
				}
				return nil
			}, nil),
			// Before all that asks which apps there are.
			srv.Hook("settings", func(ctx context.Context) error {
				if err := loadSettings(ctx, store, keys, use, logger); err != nil {
					return fmt.Errorf("the apps cannot be read: %w", err)
				}
				if w := cfg.Auth.consoleServed(use.IDs()); w != "" {
					logger.WarnContext(ctx, w)
				}
				return nil
			}, nil),
			srv.Worker("follow-settings", use.Run),
			srv.Worker("flags-catch-up", c.Need[*appflags.Service]().CatchUp),
			// Before all that makes IDs, and given up after it.
			srv.Hook("node", node.Claim, node.Release),
			srv.Worker("node-renewal", node.Run),
			srv.Serve("webhooks", dispatcher),
			srv.Serve("jobs", newScheduler(box, logger, jobs(cfg, db, c.Need[*appflags.Service](), eventsSvc, c.Need[*settings.Service](), counters, logger))),
		)

		if cfg.Events.Enabled {
			lifecycle.Add(srv.Serve("events-relay", newEventRelay(c)))
		}
		for _, src := range cfg.Platform {
			consumer, err := platform.NewConsumer(c.Need[jetstream.JetStream](), src, deletions{eventsSvc, c.Need[*appflags.Service](), logger, newAppGone(c)}, use,
				[]dove.Middleware{oteldove.Middleware(c.Need[*telemetry.Instruments]())}, logger)
			if err != nil {
				return nil, err
			}
			lifecycle.Add(srv.Serve("platform-"+src.Name, consumer))
		}

		// Stopped before the server, which waits for its calls to end.
		lifecycle.Add(srv.Serve("server", server), srv.Hook("polls", nil, c.Need[*appflags.Service]().EndPolls))
		if announcer != nil {
			lifecycle.Add(srv.Serve("announce", announcer))
		}

		started := c.Need[Options]().Started
		lifecycle.Add(srv.Hook("started", func(context.Context) error {
			bound := map[string]net.Addr{}
			for name, addr := range addrs {
				if a := addr(); a != nil {
					bound[name] = a
					logger.Info("listening", slog.String("listener", name), slog.String("address", a.String()))
				}
			}
			logger.Info("mast serving", slog.Any("apps", use.IDs()))
			if started != nil {
				started(bound)
			}
			return nil
		}, nil))
		return s, nil
	})
}

func newServer(c *ioc.Container, lifecycle *srv.App) (*rest.Server, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	use, verifier := c.Need[*live.Settings](), c.Need[rpc.Verifier]()
	auth := rpc.NewAuth(use, cfg.Operators, verifier)
	auth.ConsoleApp, auth.SettingsRoles = cfg.Auth.ConsoleApp, cfg.Auth.SettingsRoles
	auth.Console = c.Need[consoleVerifier]().Verifier
	auth.ViewerRoles, auth.EditorRoles, auth.PublisherRoles = cfg.Auth.ViewerRoles, cfg.Auth.EditorRoles, cfg.Auth.PublisherRoles
	id := c.Need[membership]().identity
	middleware := rpc.Middleware(auth, logger)

	edgeHandler := &edge.Handler{
		Flags:          c.Need[*appflags.Service](),
		Verifier:       verifier,
		Apps:           use,
		AllowedOrigins: cfg.HTTP.CORSOrigins,
		Logger:         logger,
	}
	edgeIngester := &edge.Ingester{
		Events: c.Need[*appevents.Service](),
		Base:   edgeHandler,
	}
	edgeMux := http.NewServeMux()
	edge.Register(edgeMux, edgeIngester)

	consoleHandler := newConsole(c, auth)
	httpMiddleware := []func(http.Handler) http.Handler{
		// Route /v1/edge/... directly to the lightweight edge handler before trans gateway auth.
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if len(r.URL.Path) >= 9 && r.URL.Path[:9] == "/v1/edge/" {
					edgeMux.ServeHTTP(w, r)
					return
				}
				next.ServeHTTP(w, r)
			})
		},
	}
	// The web console calls the management API from its own origin.
	if len(cfg.HTTP.CORSOrigins) > 0 {
		httpMiddleware = append(httpMiddleware, trans.CORS(trans.CORSConfig{
			AllowedOrigins: cfg.HTTP.CORSOrigins,
			AllowedMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete},
			AllowedHeaders: []string{"Authorization", "Content-Type", "Accept-Language"},
			MaxAge:         time.Hour,
		}))
	}
	httpMiddleware = append(httpMiddleware, consoleHandler.Wrap)
	if id != nil {
		middleware = append([]mw.Server{mw.Workload(id.Authenticate)}, middleware...)
		httpMiddleware = append([]func(http.Handler) http.Handler{id.HTTP}, httpMiddleware...)
		lifecycle.Add(srv.Worker("identity", id.Run))
	}
	// Not the server's own TrustedProxies: that is done before any middleware,
	// and nothing after it sees whom a request came from.
	httpMiddleware = append([]func(http.Handler) http.Handler{
		warnOfProxy(cfg.HTTP.TrustedProxies, logger), trans.TrustProxies(cfg.HTTP.TrustedProxies...),
	}, httpMiddleware...)

	server := rest.NewServer(rest.ServerOptions{
		GRPCAddr:        cfg.GRPC.Addr,
		HTTPAddr:        cfg.HTTP.Addr,
		Logger:          logger,
		GRPCTLS:         id.ServerTLS(),
		TLSConfig:       id.ServerTLS(),
		HTTPMiddleware:  httpMiddleware,
		Middleware:      middleware,
		Gateway:         rest.Options{ForwardHeaders: wardsdk.GatewayHeaders, CrossOrigin: trustedOrigins(cfg.HTTP.CORSOrigins)},
		Ready:           lifecycle.ReadyHandler(),
		Instrumentation: oteltrans.Instrumentation(c.Need[*telemetry.Instruments]()),
	})
	if err := mastv1.RegisterFlagServiceTrans(server.Gateway(), &rpc.Flags{Service: c.Need[*appflags.Service](), Auth: auth}); err != nil {
		return nil, err
	}
	if err := mastv1.RegisterEventServiceTrans(server.Gateway(), &rpc.Events{Service: c.Need[*appevents.Service](), Auth: auth}); err != nil {
		return nil, err
	}
	if err := mastv1.RegisterExperimentServiceTrans(server.Gateway(), &rpc.Experiments{Service: c.Need[*appexp.Service](), Auth: auth}); err != nil {
		return nil, err
	}
	if err := adminv1.RegisterAdminServiceTrans(server.Gateway(), &rpc.Admin{Service: c.Need[*settings.Service](), Auth: auth, Stale: c.Need[*appflags.Service]().Stale}); err != nil {
		return nil, err
	}
	return server, nil
}

// trustedOrigins lets pages of the origins listed one by one, such as the
// web console's, make changes through the management API. A wildcard cannot
// be trusted this way: pages it admits read only.
func trustedOrigins(origins []string) *http.CrossOriginProtection {
	protection := http.NewCrossOriginProtection()
	for _, o := range origins {
		_ = protection.AddTrustedOrigin(o)
	}
	return protection
}

func newConsole(c *ioc.Container, auth *rpc.Auth) *console.Handler {
	cfg, use, flags := c.Need[Config](), c.Need[*live.Settings](), c.Need[*persistence.FlagStore]()
	h := &console.Handler{
		Funnels:  c.Need[*persistence.EventStore](),
		Auth:     auth,
		Settings: cfg.consoleSettings(),
		Envs: func(ctx context.Context, app string) ([]string, error) {
			envs, err := flags.ListEnvs(ctx, app)
			return append(envs, use.KeyEnvs(app)...), err
		},
		Logger: c.Need[*slog.Logger](),
	}
	if cfg.Auth.ConsoleApp != "" {
		h.Login = &console.Login{Issuer: cfg.Auth.Issuer, ClientID: cfg.Auth.ConsoleApp}
	}
	return h
}

func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg, box := c.Need[Config](), c.Need[*outbox.Outbox]()
	pub := dovenats.NewStreamPublisher(c.Need[jetstream.JetStream](), eventStream(cfg.Events))
	return box.Relay(pub, outbox.RelayConfig{
		Interval:    cfg.Events.Interval,
		Concurrency: cfg.Events.Concurrency,
		Retention:   cfg.Events.Retention,
		Retry:       c.Need[*otelresil.Metrics]().Retry("events", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 30 * time.Second}),
		Claimer:     box.Claimer(),
		Logger:      c.Need[baseLogger]().Logger,
	})
}

// eventStream is the stream of mast's events, over every subject under the
// prefix, kept for MaxAge. It describes the one that mast creates: an
// existing stream is left as its owner configured it.
func eventStream(cfg EventsConfig) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name:        cfg.Stream,
		Description: "mast events: flag releases, kill switches, experiment conclusions, and ingested events",
		Subjects:    []string{cfg.SubjectPrefix + ".>"},
		MaxAge:      cfg.MaxAge,
		Storage:     jetstream.FileStorage,
		Duplicates:  2 * time.Minute,
	}
}

func newDispatcher(c *ioc.Container) (*hail.Dispatcher, error) {
	cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
	ins := c.Need[*telemetry.Instruments]()
	send := &hail.Sender{UserAgent: "mast", Client: c.Need[*outbound.Networks]().Client()}
	return hail.NewDispatcher(c.Need[*hail.Queue](), c.Need[*live.Settings](), hail.DispatcherConfig{
		Lifetime:   cfg.Webhooks.Lifetime,
		Timeout:    cfg.Webhooks.Timeout,
		Logger:     logger,
		Send:       send.Send,
		Middleware: []hail.Middleware{otelhail.Middleware(ins)},
		Extract:    otelhail.Extract(ins),
	})
}

// warnOfProxy says once that requests come through a proxy that is not among
// trusted. All behind it are then one address, with one limit on events. It
// goes before trans.TrustProxies, which puts the visitor's address in place of
// the proxy's.
func warnOfProxy(trusted []netip.Prefix, logger *slog.Logger) func(http.Handler) http.Handler {
	var warned atomic.Bool
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Forwarded-For") != "" && !warned.Load() && !trustedPeer(trusted, r) && warned.CompareAndSwap(false, true) {
				// A public address may be a visitor's, who can send the header too.
				from := "a public address"
				if peer, err := netip.ParseAddr(trans.RemoteIP(r)); err != nil {
					from = "no address, such as a socket"
				} else if peer = peer.Unmap(); peer.IsPrivate() || peer.IsLoopback() || peer.IsLinkLocalUnicast() {
					from = peer.String()
				}
				logger.WarnContext(r.Context(), "a request has X-Forwarded-For, but http.trusted_proxies does not list the address it came from: if that is your proxy or gateway, all visitors share its address and one limit on events; list it there",
					slog.String("from", from))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// trustedPeer reports whether r came straight from one of trusted.
func trustedPeer(trusted []netip.Prefix, r *http.Request) bool {
	peer, err := netip.ParseAddr(trans.RemoteIP(r))
	return err == nil && slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(peer.Unmap().WithZone("")) })
}
