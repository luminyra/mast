package mast

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/srv"
)

// deletions deletes the users that ward says were deleted. For the rest it is
// the events service.
type deletions struct {
	*appevents.Service
	flags  *appflags.Service
	logger *slog.Logger
}

var _ platform.Events = deletions{}

func (d deletions) DeleteUser(ctx context.Context, appID, subjectID string, told domain.Event) (bool, error) {
	deleted, err := d.Service.DeleteUser(ctx, appID, subjectID, told)
	if err != nil || !deleted {
		return deleted, err
	}
	// Flags are changed by people alone. mast tells them, but not whom: the
	// log would keep that.
	named, err := d.flags.NamedSubjects(ctx, appID, func(_ context.Context, _ []string) (map[string]bool, error) {
		return map[string]bool{subjectID: true}, nil
	})
	if err != nil {
		d.logger.WarnContext(ctx, "not known whether flag rules name a deleted user", slog.String("app", appID), slog.Any("error", err))
		return true, nil
	}
	for _, n := range named {
		d.logger.WarnContext(ctx, "a flag rule names a deleted user; mast user status lists them, to be taken out and published",
			slog.String("app", appID), slog.String("env", n.Env), slog.String("flag", n.Flag), slog.String("rule", n.Rule), slog.Bool("draft", n.Version == 0))
	}
	return true, nil
}

// EraseUsers deletes users of app from a mast that may be serving meanwhile,
// and returns when nothing in PostgreSQL has them any more.
func EraseUsers(ctx context.Context, args []string, o Options, app string, users []string, out io.Writer) error {
	return offline(ctx, args, o, app, func(events *appevents.Service, flags *appflags.Service) error {
		for i, id := range users {
			deleted, err := events.EraseUser(ctx, app, id)
			if err != nil {
				return fmt.Errorf("user %d of %d: %w; those before are deleted", i+1, len(users), err)
			}
			if !deleted {
				_, _ = fmt.Fprintf(out, "user %d of %d is being deleted already\n", i+1, len(users))
			}
		}
		if _, err := events.EraseStored(ctx, math.MaxInt64); err != nil {
			return fmt.Errorf("the users are noted as deleted, and the serving mast goes on with it: %w", err)
		}
		return status(ctx, events, flags, app, out)
	})
}

// UserStatus writes to out which deletions in app are under way, and which
// flag rules name a deleted user.
func UserStatus(ctx context.Context, args []string, o Options, app string, out io.Writer) error {
	return offline(ctx, args, o, app, func(events *appevents.Service, flags *appflags.Service) error {
		return status(ctx, events, flags, app, out)
	})
}

func status(ctx context.Context, events *appevents.Service, flags *appflags.Service, app string, out io.Writer) error {
	counts, err := events.ErasureStatus(ctx, app)
	if err != nil {
		return err
	}
	if len(counts) == 0 {
		_, _ = fmt.Fprintln(out, "no deletion is under way")
	}
	for _, n := range counts {
		where := "in the stored events"
		if n.Stage == appevents.StageStored || n.Stage == appevents.StageArchived {
			where = "in the archive alone"
		}
		_, _ = fmt.Fprintf(out, "deleted users still %s: %d, the first deleted at %s\n", where, n.Count, n.Oldest.Format(time.RFC3339))
	}
	named, err := flags.NamedSubjects(ctx, app, func(ctx context.Context, subjects []string) (map[string]bool, error) {
		return events.Erased(ctx, app, subjects)
	})
	if err != nil {
		return err
	}
	for _, n := range named {
		where := "the draft"
		if n.Version > 0 {
			where = fmt.Sprintf("release %d", n.Version)
		}
		_, _ = fmt.Fprintf(out, "rule %q of flag %q in %s of %s names the deleted user %s\n", n.Rule, n.Flag, where, n.Env, n.Subject)
	}
	return nil
}

// offline runs fn with services on the database of mast's configuration.
// Nothing listens, and no job runs.
func offline(ctx context.Context, args []string, o Options, app string, fn func(*appevents.Service, *appflags.Service) error) error {
	return assemble(ctx, args, o, func(c *ioc.Container) error {
		cfg, err := c.Resolve[Config]()
		if err != nil {
			return err
		}
		if !slices.Contains(cfg.AppIDs(), app) {
			return srv.UsageError(fmt.Errorf("app %q is not in the configuration", app))
		}
		db, err := c.Resolve[*cask.DB]()
		if err != nil {
			return err
		}
		// The tables are the serving mast's to make.
		if _, err := db.Get[int](ctx, `SELECT count(*) FROM erasure_key`, cask.Args{}); err != nil {
			return fmt.Errorf("this version of mast has not started on the database: %w", err)
		}
		events, err := c.Resolve[*appevents.Service]()
		if err != nil {
			return err
		}
		flags, err := c.Resolve[*appflags.Service]()
		if err != nil {
			return err
		}
		return fn(events, flags)
	})
}
