package mast

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/postgres"
	"github.com/luminyra/disc"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/hail"
	"github.com/luminyra/ioc"
	"github.com/luminyra/mast/internal/adapter/archive"
	"github.com/luminyra/mast/internal/adapter/audit"
	"github.com/luminyra/mast/internal/adapter/ids"
	"github.com/luminyra/mast/internal/adapter/limits"
	"github.com/luminyra/mast/internal/adapter/live"
	"github.com/luminyra/mast/internal/adapter/outbound"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/obs/otelcask"
	"github.com/luminyra/obs/oteldove"
	"github.com/luminyra/obs/otelhail"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/silo"
	"github.com/luminyra/srv"
	"github.com/luminyra/wake"
	"github.com/luminyra/writ"
	"github.com/luminyra/writ/otelwrit"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/metric"
)

type membership struct {
	discoverer disc.Discoverer
	announcer  *disc.Announcer
	identity   *workload.Identity
}

// natsConn is the connection to NATS, and what measures it.
type natsConn struct {
	*natsgo.Conn
	gauge metric.Registration
}

func (c natsConn) Close() error {
	if c.gauge != nil {
		_ = c.gauge.Unregister()
	}
	if c.Conn != nil {
		c.Conn.Close()
	}
	return nil
}

type (
	eventIDGen struct{ *ids.Generator }
	expIDGen   struct{ *ids.Generator }
)

func registerAdapters(c *ioc.Container) {
	c.Provide(func(c *ioc.Container) (*telemetry.Instruments, error) {
		cfg, o := c.Need[Config](), c.Need[Options]()
		tc := cfg.Telemetry
		tc.Prometheus = tc.Prometheus || !cfg.Internal.Disabled
		ins, err := telemetry.Setup(context.Background(), tc,
			telemetry.WithService("mast", o.Version),
			telemetry.WithErrorLogger(c.Need[baseLogger]().Logger))
		if err != nil {
			return nil, fmt.Errorf("telemetry: %w", err)
		}
		return ins, nil
	})
	c.Provide(func(c *ioc.Container) (*otelresil.Metrics, error) {
		return otelresil.New(c.Need[*telemetry.Instruments]()), nil
	})
	c.Provide(func(c *ioc.Container) (*cask.DB, error) {
		db, err := cask.Open(postgres.Driver, c.Need[Config]().Database, cask.Config{
			Dialect: cask.Postgres,
			Hook:    otelcask.Hook(c.Need[*telemetry.Instruments]()),
		})
		if err != nil {
			return nil, fmt.Errorf("database: %w", err)
		}
		return db, nil
	})
	c.Provide(func(c *ioc.Container) (*wake.SQL, error) {
		return wake.NewSQL(c.Need[*cask.DB](), wake.SQLConfig{})
	})
	c.Provide(func(c *ioc.Container) (*wake.Recorder, error) {
		return wake.New(c.Need[*wake.SQL](), wake.Options{Chain: true})
	})
	c.Provide(func(c *ioc.Container) (appflags.Audit, error) {
		return audit.Wake{R: c.Need[*wake.Recorder]()}, nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.FlagStore, error) {
		return persistence.NewFlagStore(c.Need[*cask.DB]()), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.EventStore, error) {
		return persistence.NewEventStore(c.Need[*cask.DB]()), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.ExperimentStore, error) {
		return persistence.NewExperimentStore(c.Need[*cask.DB]()), nil
	})
	c.Provide(func(c *ioc.Container) (*persistence.SettingsStore, error) {
		return persistence.NewSettingsStore(c.Need[*cask.DB]()), nil
	})
	c.Provide(func(c *ioc.Container) (*outbox.Outbox, error) {
		return outbox.New(c.Need[*cask.DB]().Pool(), outbox.Config{Table: persistence.OutboxTable, Dialect: outbox.Postgres})
	})
	c.Provide(func(c *ioc.Container) (*hail.Queue, error) {
		db := c.Need[*cask.DB]()
		return hail.NewQueue(db.Pool(), hail.QueueConfig{
			Table:  persistence.WebhookTable,
			TxOf:   db.TxOf,
			Inject: otelhail.Inject(c.Need[*telemetry.Instruments]()),
		})
	})
	c.Provide(func(c *ioc.Container) (*resil.SQLCounterStore, error) {
		return resil.NewSQLCounterStore(c.Need[*cask.DB]().Pool(), "mast_limits")
	})
	c.Provide(func(c *ioc.Container) (*limits.Limiter, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		return limits.New(c.Need[*resil.SQLCounterStore](), limits.Config{
			Backend:  cfg.Limits.IngestPerWindow,
			Users:    cfg.Limits.UsersPerWindow,
			Visitors: cfg.Limits.VisitorsPerWindow,
			Client:   cfg.Limits.ClientPerWindow,
			Window:   cfg.Limits.Window,
		}, warnOfLimits(logger))
	})
	c.Provide(func(c *ioc.Container) (*ids.Node, error) {
		return &ids.Node{DB: c.Need[*cask.DB](), ID: c.Need[Config]().NodeID, Logger: c.Need[*slog.Logger]()}, nil
	})
	c.Provide(func(c *ioc.Container) (eventIDGen, error) {
		g, err := ids.New(context.Background(), c.Need[*ids.Node](), "ev_")
		return eventIDGen{g}, err
	})
	c.Provide(func(c *ioc.Container) (expIDGen, error) {
		g, err := ids.New(context.Background(), c.Need[*ids.Node](), "exp_")
		return expIDGen{g}, err
	})
	c.Provide(func(c *ioc.Container) (*outbound.Publisher, error) {
		cfg := c.Need[Config]()
		var box *outbox.Outbox
		if cfg.Events.Enabled {
			box = c.Need[*outbox.Outbox]()
		}
		return &outbound.Publisher{
			DB:      c.Need[*cask.DB](),
			Outbox:  box,
			Queue:   c.Need[*hail.Queue](),
			Prefix:  cfg.Events.SubjectPrefix,
			Accepts: c.Need[*live.Settings]().Accepts,
			IDs:     c.Need[eventIDGen]().Next,
		}, nil
	})
	c.Provide(func(c *ioc.Container) (appevents.Archive, error) {
		cfg := c.Need[Config]().Archive
		if !cfg.Enabled {
			return nil, nil
		}
		if cfg.Dir != "" {
			return archive.Dir(cfg.Dir), nil
		}
		sc, err := silo.New(silo.Config{
			Endpoint:        cfg.Silo.Endpoint,
			Region:          cfg.Silo.Region,
			Bucket:          cfg.Silo.Bucket,
			AccessKeyID:     cfg.Silo.AccessKeyID,
			SecretAccessKey: cfg.Silo.SecretAccessKey,
			PathStyle:       cfg.Silo.PathStyle,
		})
		if err != nil {
			return nil, fmt.Errorf("archive silo: %w", err)
		}
		return archive.Silo{Client: sc, Prefix: cfg.Prefix}, nil
	})
	c.Provide(func(c *ioc.Container) (membership, error) {
		cfg, logger := c.Need[Config](), c.Need[*slog.Logger]()
		d, a, err := discovery.Join(cfg.Discovery, "mast", nil, logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("discovery: %w", err))
		}
		id, err := workload.New(cfg.Identity, "mast", logger)
		if err != nil {
			return membership{}, srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		return membership{discoverer: d, announcer: a, identity: id}, nil
	})
	registerSettings(c)
	c.Provide(func(c *ioc.Container) (natsConn, error) {
		// mast serves flags and takes events without NATS: what it publishes
		// waits in the outbox, and the platform's events in their streams. So
		// a missing connection is a metric and lines in the log, not a
		// condition of being ready.
		nc, err := dovenats.Connect(c.Need[Config]().NATS, dovenats.ConnectOptions{Name: "mast", Logger: c.Need[*slog.Logger](), Retry: true})
		if err != nil {
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		gauge, err := oteldove.ObserveConnection(c.Need[*telemetry.Instruments](), "nats", nc)
		if err != nil {
			nc.Close()
			return natsConn{}, fmt.Errorf("nats: %w", err)
		}
		return natsConn{Conn: nc, gauge: gauge}, nil
	})
	c.Provide(func(c *ioc.Container) (jetstream.JetStream, error) {
		js, err := jetstream.New(c.Need[natsConn]().Conn)
		if err != nil {
			return nil, fmt.Errorf("jetstream: %w", err)
		}
		return js, nil
	})

	// Application services.
	c.Provide(func(c *ioc.Container) (*appflags.Service, error) {
		s := appflags.New(c.Need[*persistence.FlagStore](), c.Need[appflags.Audit](), c.Need[*outbound.Publisher](), appflags.NewHub())
		s.InstanceTTL, s.Logger, s.Layers = c.Need[Config]().Retention.Instances, c.Need[*slog.Logger](), commandLayers(c)
		return s, observeStale(c.Need[*telemetry.Instruments]().MeterProvider().Meter("github.com/luminyra/mast"), s)
	})
	c.Provide(func(c *ioc.Container) (*appevents.Service, error) {
		svc := appevents.New(
			c.Need[*persistence.EventStore](),
			c.Need[appevents.Archive](),
			c.Need[*limits.Limiter](),
			c.Need[*outbound.Publisher](),
			c.Need[eventIDGen](),
			c.Need[appflags.Audit](),
		)
		svc.Layers = commandLayers(c)
		left, err := c.Need[*telemetry.Instruments]().MeterProvider().Meter("github.com/luminyra/mast").Int64Counter("mast.archive.objects.unreadable",
			metric.WithUnit("{object}"), metric.WithDescription("Objects of the archive that deleted users could not be taken out of."))
		if err != nil {
			return nil, err
		}
		left.Add(context.Background(), 0) // for an alert to have it before the first
		logger := c.Need[*slog.Logger]()
		svc.Unreadable = func(ctx context.Context, key string, err error) {
			left.Add(ctx, 1)
			logger.ErrorContext(ctx, "an object of the archive cannot be read or written, so deleted users may still be in it; repair it, or delete it", slog.String("key", key), slog.Any("error", err))
		}
		return svc, nil
	})
	c.Provide(func(c *ioc.Container) (*appexp.Service, error) {
		svc := appexp.New(
			c.Need[*persistence.ExperimentStore](),
			c.Need[*persistence.EventStore](),
			c.Need[appflags.Audit](),
			c.Need[*outbound.Publisher](),
			c.Need[expIDGen](),
		)
		svc.Layers = commandLayers(c)
		return svc, nil
	})
}

// commandLayers are the outermost layers of every writ command: OpenTelemetry
// spans and duration metrics, and structured logging with mast refusals at
// info level.
func commandLayers(c *ioc.Container) []writ.Layer {
	return []writ.Layer{
		otelwrit.Middleware(c.Need[*telemetry.Instruments](), otelwrit.RefusedWhen(fault.Refused)),
		writ.Log(c.Need[*slog.Logger](), writ.RefusedWhen(fault.Refused)),
	}
}

// observeStale measures for how long s has not served the latest release of an
// environment, and of how many the latest cannot be read. Which they are is in
// the log and in the console.
func observeStale(meter metric.Meter, s *appflags.Service) error {
	seconds, err := meter.Float64ObservableGauge("mast.flags.stale.duration", metric.WithUnit("s"),
		metric.WithDescription("For how long the latest release of an environment has not been served, of the environment for which it has been longest."))
	if err != nil {
		return err
	}
	unreadable, err := meter.Int64ObservableGauge("mast.flags.unreadable", metric.WithUnit("{environment}"),
		metric.WithDescription("Environments whose latest release cannot be read."))
	if err != nil {
		return err
	}
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		longest, count := 0.0, int64(0)
		for _, x := range s.Stale("") {
			longest = max(longest, time.Since(x.Since).Seconds())
			if x.Unreadable > 0 {
				count++
			}
		}
		o.ObserveFloat64(seconds, longest)
		o.ObserveInt64(unreadable, count)
		return nil
	}, seconds, unreadable)
	return err
}

// warnOfLimits logs that events could not be counted, and why, but not whose:
// what wraps the reason names the counter, which has a visitor's address or a
// user's ID in it.
func warnOfLimits(logger *slog.Logger) func(error) {
	return func(err error) {
		for inner := err; inner != nil; inner = errors.Unwrap(inner) {
			err = inner
		}
		logger.Warn("ingest rate limit store unavailable", slog.Any("error", err))
	}
}
