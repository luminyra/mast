package mast

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/sl"
)

// Options configures Run for main() or integration tests.
type Options struct {
	Version string
	Log     io.Writer
	Lookup  func(string) (string, bool)
	Started func(map[string]net.Addr)
}

// Run loads configuration, wires mast via ioc, and runs until ctx ends.
func Run(ctx context.Context, args []string, o Options) error {
	return assemble(ctx, args, o, func(c *ioc.Container) error {
		service, err := c.Resolve[*Service]()
		if err != nil {
			return err
		}
		live, err := c.Resolve[*conf.Live[Config]]()
		if err != nil {
			return err
		}
		service.Watch(live)
		return service.Run(ctx)
	})
}

// assemble loads the configuration, runs fn with the providers of mast and
// closes what they made.
func assemble(ctx context.Context, args []string, o Options, fn func(*ioc.Container) error) (err error) {
	out := o.Log
	if out == nil {
		out = os.Stderr
	}
	live, err := WatchConfig(args, o.Lookup, out)
	if err != nil {
		return err
	}
	cfg := *live.Get()
	logger := sl.New(out, cfg.Log, telemetry.LogMiddleware())
	slog.SetDefault(logger)

	c := ioc.New()
	Register(c, live, o, logger)
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(ctx))
	}()
	return fn(c)
}

// Register registers every provider of mast in c.
func Register(c *ioc.Container, live *conf.Live[Config], o Options, logger *slog.Logger) {
	c.Supply(o)
	c.Supply(live)
	c.Supply(*live.Get())
	c.Supply(baseLogger{logger})
	c.Provide(func(c *ioc.Container) (*slog.Logger, error) {
		l := slog.New(c.Need[*telemetry.Instruments]().LogHandler(logger.Handler()))
		slog.SetDefault(l)
		return l, nil
	})
	registerAdapters(c)
	registerService(c)
}

type baseLogger struct{ *slog.Logger }
