// Package platform consumes domain events published on NATS JetStream by
// other Luminyra services (ward, till, lark and murmur) and ingests them
// into mast so apps get core conversion and guardrail metrics automatically.
package platform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/errs"
	appevents "github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/mast/internal/application/settings"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	ward "github.com/luminyra/ward/event"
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

// Events takes events into an app's metrics, and deletes its users.
type Events interface {
	IngestPlatform(ctx context.Context, appID string, batch []evdomain.Event, clientSentAt time.Time) (appevents.IngestResult, error)
	// DeleteUser deletes the user that told says was deleted. It reports false
	// when they were deleted before.
	DeleteUser(ctx context.Context, appID, subjectID string, told evdomain.Event) (bool, error)
	// AppDeleted deletes an app that ward says was deleted, and what is stored of
	// it.
	AppDeleted(ctx context.Context, m ward.Message[ward.AppData]) error
}

// Apps are the apps that mast serves now, which operators change.
type Apps interface {
	// App returns what mast does for an app.
	App(id string) settings.State
}

// handlerTimeout bounds the handling of an event. What a large app has takes a
// while to delete; what is cut short goes on with the next delivery.
const handlerTimeout = 5 * time.Minute

// NewConsumer returns the consumer of one platform stream, once across mast's
// replicas, which gives the events of apps to events. It subscribes once there
// is a connection and the stream exists, and again when it is deleted: mast
// serves on without it. An event that fails is tried again for as long as the
// stream keeps it, every five minutes in the end: one that tells of a deleted
// user must not be lost to a database that is away for some hours.
func NewConsumer(js jetstream.JetStream, cfg SourceConfig, events Events, apps Apps, middleware []dove.Middleware, logger *slog.Logger) (*dove.Consumer, error) {
	logger = logger.With(slog.String("source", cfg.Name))
	prefix := strings.TrimSuffix(cmp.Or(cfg.SubjectPrefix, sources[cfg.Name].prefix), ".")
	consumer, err := dovenats.NewConsumer(dovenats.Config{JS: js, Stream: cfg.Stream},
		dovenats.Subscription{Topic: prefix + ".>", Group: cmp.Or(cfg.Group, "mast-"+cfg.Name)},
		handler(cfg, events, apps, logger),
		dove.ConsumerConfig{Concurrency: cmp.Or(cfg.Concurrency, 4), HandlerTimeout: handlerTimeout, Middleware: middleware, Logger: logger})
	if err != nil {
		return nil, fmt.Errorf("platform %s: %w", cfg.Name, err)
	}
	return consumer, nil
}

func handler(cfg SourceConfig, events Events, apps Apps, logger *slog.Logger) dove.Handler {
	var told sync.Map // the unknown types that the log has named
	return func(ctx context.Context, msg dove.Message) error {
		if cfg.Name == "ward" {
			if typ, err := ward.TypeOf(msg.Payload); err == nil && typ == ward.AppDeleted {
				m, err := ward.Decode[ward.AppData](msg.ID, msg.Payload)
				if err != nil {
					logger.WarnContext(ctx, "platform event skipped", slog.String("id", msg.ID), slog.Any("error", err))
					return nil
				}
				return events.AppDeleted(ctx, m)
			}
		}
		ev, err := Decode(cfg.Name, msg)
		if errors.Is(err, errNotTaken) {
			return nil
		}
		if unknown, ok := errors.AsType[errUnknownType](err); ok {
			// Nothing is lost that mast was meant to count, so it is no warning,
			// and once for each type is enough.
			if _, again := told.LoadOrStore(unknown, true); !again {
				logger.InfoContext(ctx, "platform event type not known to this version", slog.String("type", string(unknown)))
			}
			return nil
		}
		if err != nil {
			// No retry would read it.
			logger.WarnContext(ctx, "platform event skipped", slog.String("id", msg.ID), slog.Any("error", err))
			return nil
		}
		// What is stored of an app that is turned off stays, so that its users
		// are deleted all the same.
		if app := apps.App(ev.AppID); !app.Served || !app.Enabled && ev.Name != evdomain.UserDeleted {
			return nil
		}
		ev.Env = cmp.Or(cfg.Env, "prod")
		if ev.Name == evdomain.UserDeleted {
			_, err = events.DeleteUser(ctx, ev.AppID, ev.SubjectID, ev)
			if code, _ := errs.Code.From(err); code == fault.CodeInvalidArgument {
				logger.WarnContext(ctx, "a deletion of no user skipped", slog.String("id", msg.ID), slog.Any("error", err))
				return nil
			}
			return err
		}
		_, err = events.IngestPlatform(ctx, ev.AppID, []evdomain.Event{ev}, time.Time{})
		return err
	}
}
