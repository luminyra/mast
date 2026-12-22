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

// Consumer subscribes to one platform JetStream stream and ingests its events.
type Consumer struct {
	JS         jetstream.JetStream
	Config     SourceConfig
	Events     *appevents.Service
	Apps       []string
	Middleware []dove.Middleware
	Logger     *slog.Logger
	Retry      time.Duration
}

const maxWait = 30 * time.Second

// Run consumes messages until ctx is canceled, resubscribing if the stream is
// created later or temporarily interrupted.
func (c *Consumer) Run(ctx context.Context) error {
	first := cmp.Or(c.Retry, time.Second)
	delay := first
	log := cmp.Or(c.Logger, slog.Default())
	for {
		started := time.Now()
		err := c.consume(ctx, log)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(started) > maxWait {
			delay = first
		}
		log.WarnContext(ctx, "platform consumer stopped; retrying",
			slog.String("source", c.Config.Name),
			slog.String("stream", c.Config.Stream),
			slog.Duration("in", delay),
			slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, maxWait)
	}
}

func (c *Consumer) consume(ctx context.Context, log *slog.Logger) error {
	group := c.Config.Group
	if group == "" {
		group = "mast-" + c.Config.Name
	}
	topic := strings.TrimSuffix(cmp.Or(c.Config.SubjectPrefix, sources[c.Config.Name].prefix), ".") + ".>"
	src, err := dovenats.NewSubscription(
		dovenats.Config{JS: c.JS, Stream: c.Config.Stream},
		dovenats.Subscription{Topic: topic, Group: group},
	)
	if err != nil {
		return err
	}
	consumer := dove.NewConsumer(src, c.handle, dove.ConsumerConfig{
		Concurrency: cmp.Or(c.Config.Concurrency, 4),
		MaxAttempts: 50,
		Middleware:  c.Middleware,
		Logger:      log,
		Backoff:     resil.Retry{Delay: time.Second, MaxDelay: 2 * time.Minute, Multiplier: 2, Jitter: 0.2},
	})
	if err := consumer.Start(ctx); err != nil {
		_ = src.Close()
		return fmt.Errorf("platform %s: %w", c.Config.Name, err)
	}
	done := make(chan error, 1)
	go func() { done <- consumer.Wait() }()
	select {
	case err := <-done:
		_ = consumer.Close()
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return errors.Join(consumer.Shutdown(stop), consumer.Close())
}

func (c *Consumer) handle(ctx context.Context, msg dove.Message) error {
	log := cmp.Or(c.Logger, slog.Default()).With(slog.String("source", c.Config.Name), slog.String("id", msg.ID))
	ev, err := Decode(c.Config.Name, msg)
	if errors.Is(err, errNotTaken) {
		return nil
	}
	if err != nil {
		// No retry would read it.
		log.WarnContext(ctx, "platform event skipped", slog.Any("error", err))
		return nil
	}
	if len(c.Apps) > 0 && !slices.Contains(c.Apps, ev.AppID) {
		return nil
	}
	ev.Env = cmp.Or(c.Config.Env, "prod")
	_, err = c.Events.IngestBatch(ctx, ev.AppID, []evdomain.Event{ev}, time.Time{})
	if err != nil {
		log.WarnContext(ctx, "platform event ingest failed", slog.Any("error", err))
	}
	return err
}
