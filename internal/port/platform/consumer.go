// Package platform consumes domain events published on NATS JetStream by
// other Luminyra services (ward, till, lark, weir, berth) and ingests them
// into mast so apps get core conversion and guardrail metrics automatically.
package platform

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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
	// Name is the platform service prefix, e.g. "ward", "till", "lark", "weir", "berth".
	Name          string `toml:"name"`
	Stream        string `toml:"stream"`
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
	topic := strings.TrimSuffix(c.Config.SubjectPrefix, ".") + ".>"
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
	ev, ok := DecodePlatformEvent(c.Config.Name, c.Config.Env, msg)
	if !ok {
		return nil
	}
	if len(c.Apps) > 0 && !slices.Contains(c.Apps, ev.AppID) {
		return nil
	}
	_, err := c.Events.IngestBatch(ctx, ev.AppID, []evdomain.Event{ev}, time.Time{})
	if err != nil && c.Logger != nil {
		c.Logger.WarnContext(ctx, "platform event ingest failed",
			slog.String("source", c.Config.Name),
			slog.String("event_id", ev.EventID),
			slog.Any("error", err))
	}
	return err
}

// DecodePlatformEvent translates a generic Luminyra NATS event JSON envelope
// (ward, till, lark, weir, berth) into a structured mast Event.
func DecodePlatformEvent(source, env string, msg dove.Message) (evdomain.Event, bool) {
	if env == "" {
		env = "prod"
	}
	var raw map[string]any
	if err := json.Unmarshal(msg.Payload, &raw); err != nil {
		return evdomain.Event{}, false
	}

	typ := str(raw, "type")
	if typ == "" {
		typ = msg.Topic
	}
	appID := str(raw, "appId", "app_id", "app")
	data, _ := raw["data"].(map[string]any)
	if appID == "" && data != nil {
		appID = str(data, "appId", "app_id", "app")
	}
	if appID == "" {
		return evdomain.Event{}, false
	}

	subjectID := extractSubject(raw, data)
	if subjectID == "" {
		subjectID = "system:" + source
	}
	orgID := str(raw, "orgId", "org_id")
	if orgID == "" && data != nil {
		orgID = str(data, "orgId", "org_id")
	}
	val := extractNumericValue(data)
	occ := msg.Time
	if ts := str(raw, "timestamp"); ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			occ = parsed
		}
	}

	eventID := msg.ID
	if eventID != "" {
		eventID = source + ":" + eventID
	}

	props := map[string]any{"platform_source": source, "raw_type": typ}
	if data != nil {
		maps.Copy(props, data)
	}

	return evdomain.Event{
		EventID:    eventID,
		AppID:      appID,
		Env:        env,
		Name:       source + "." + typ,
		SubjectID:  subjectID,
		OrgID:      orgID,
		Source:     "platform:" + source,
		Value:      val,
		Properties: props,
		OccurredAt: occ,
	}, true
}

func extractSubject(raw, data map[string]any) string {
	if s := str(raw, "userId", "user_id", "subject", "customerId", "customer_id"); s != "" {
		return s
	}
	if data == nil {
		return ""
	}
	if s := str(data, "userId", "user_id", "subject", "customerId", "customer_id", "memberId", "ownerId"); s != "" {
		return s
	}
	for _, nestedKey := range []string{"payment", "subscription", "user", "session", "invoice", "install"} {
		if sub, ok := data[nestedKey].(map[string]any); ok {
			if s := str(sub, "customerId", "customer_id", "userId", "user_id", "ownerId", "id"); s != "" {
				return s
			}
		}
	}
	return ""
}

func extractNumericValue(data map[string]any) *float64 {
	if data == nil {
		return nil
	}
	for _, k := range []string{"amount", "cost", "latencyMs", "latency_ms", "tokens"} {
		if f, ok := data[k].(float64); ok {
			return &f
		}
	}
	if pay, ok := data["payment"].(map[string]any); ok {
		if f, ok := pay["amount"].(float64); ok {
			return &f
		}
	}
	return nil
}

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}
