// Package platform consumes domain events published on NATS JetStream by
// other Luminyra services (ward, till and lark) and ingests them
// into mast so apps get core conversion and guardrail metrics automatically.
package platform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	appevents "github.com/luminyra/mast/internal/application/events"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

// SourceConfig configures one Luminyra platform NATS stream to ingest.
type SourceConfig struct {
	// Name is the service, one of Sources.
	Name   string `toml:"name"`
	Stream string `toml:"stream"`
	// SubjectPrefix is the service's own subject_prefix setting, when set.
	SubjectPrefix string `toml:"subject_prefix"`
	Group         string `toml:"group"`
	Env           string `toml:"env"`
	Concurrency   int    `toml:"concurrency"`
}

// ingester takes events into an app's metrics, as *appevents.Service does.
type ingester interface {
	IngestPlatform(ctx context.Context, appID string, batch []evdomain.Event, clientSentAt time.Time) (appevents.IngestResult, error)
}

// NewConsumer returns the consumer of one platform stream, once across mast's
// replicas, which gives the events of apps to events. It subscribes once the
// stream exists and again when it is deleted: mast serves on without it. An
// event that fails every attempt, which takes over an hour, is logged and
// dropped, since the stream is the other service's to configure.
func NewConsumer(js jetstream.JetStream, cfg SourceConfig, events ingester, apps []string, middleware []dove.Middleware, logger *slog.Logger) (*dove.Consumer, error) {
	logger = logger.With(slog.String("source", cfg.Name))
	prefix := strings.TrimSuffix(cmp.Or(cfg.SubjectPrefix, sources[cfg.Name].prefix), ".")
	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: prefix + ".>", Group: cmp.Or(cfg.Group, "mast-"+cfg.Name)},
		dovenats.SubscriberOptions{Logger: logger})
	if err != nil {
		return nil, fmt.Errorf("platform %s: %w", cfg.Name, err)
	}
	return dove.NewConsumer(src, handler(cfg, events, apps, logger), dove.ConsumerConfig{
		Concurrency: cmp.Or(cfg.Concurrency, 4),
		MaxAttempts: 50,
		Middleware:  middleware,
		Logger:      logger,
		Backoff:     resil.Retry{Delay: time.Second, MaxDelay: 2 * time.Minute, Multiplier: 2, Jitter: 0.2},
	}), nil
}

func handler(cfg SourceConfig, events ingester, apps []string, logger *slog.Logger) dove.Handler {
	return func(ctx context.Context, msg dove.Message) error {
		ev, err := Decode(cfg.Name, msg)
		if errors.Is(err, errNotTaken) {
			return nil
		}
		if err != nil {
			// No retry would read it.
			logger.WarnContext(ctx, "platform event skipped", slog.String("id", msg.ID), slog.Any("error", err))
			return nil
		}
		if !slices.Contains(apps, ev.AppID) {
			return nil
		}
		ev.Env = cmp.Or(cfg.Env, "prod")
		_, err = events.IngestPlatform(ctx, ev.AppID, []evdomain.Event{ev}, time.Time{})
		return err
	}
}
