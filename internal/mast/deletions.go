package mast

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/ioc"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/srv"
	wardevent "github.com/luminyra/ward/event"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/luminyra/ward/sdk/go/leavers"
)

// deletions deletes the users that ward says were deleted. For the rest it is
// the events service.
type deletions struct {
	*appevents.Service
	flags  *appflags.Service
	logger *slog.Logger
	gone   func(ctx context.Context, m wardevent.Message[wardevent.AppData]) error
}

func (d deletions) AppDeleted(ctx context.Context, m wardevent.Message[wardevent.AppData]) error {
	return d.gone(ctx, m)
}

// newAppGone deletes an app and what is stored of it, once ward says itself that it
// is gone. What another replica still took of it goes with the next clean-up.
func newAppGone(c *ioc.Container) func(context.Context, wardevent.Message[wardevent.AppData]) error {
	set, events := c.Need[*settings.Service](), c.Need[*appevents.Service]()
	directory, _ := set.Ward.(*apps.Directory)
	return directory.WhenDeleted(func(ctx context.Context, app string) error {
		if err := set.AppGone(ctx, app); err != nil {
			return err
		}
		return events.EmptyApp(ctx, app)
	}, c.Need[*slog.Logger]())
}

// deletedApps returns the IDs of the apps that were deleted, and are not served
// again.
func deletedApps(ctx context.Context, set *settings.Service) ([]string, error) {
	list, err := set.DeletedApps(ctx)
	ids := make([]string, len(list))
	for i, d := range list {
		ids[i] = d.App
	}
	return ids, err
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
	unread, err := d.flags.Unread(ctx, appID)
	if err != nil {
		d.logger.WarnContext(ctx, "not known whether flag rules name a deleted user", slog.String("app", appID), slog.Any("error", err))
	}
	for _, u := range unread {
		d.logger.WarnContext(ctx, "not known whether flag rules name a deleted user, as they cannot be read",
			slog.String("app", appID), slog.String("env", u.Env), slog.Int64("version", u.Version), slog.Bool("draft", u.Version == 0))
	}
	return true, nil
}

// tellUnread writes to out which flag rules nobody has looked into.
func tellUnread(ctx context.Context, flags *appflags.Service, app string, out io.Writer) error {
	unread, err := flags.Unread(ctx, app)
	for _, u := range unread {
		_, _ = fmt.Fprintf(out, "%s cannot be read by this mast: whether its flag rules name a user was not checked\n", u)
	}
	return err
}

// EraseUsers finds the users of app whom ward deleted without mast hearing of
// it, among ids or, without any, among all whom mast has something of, and
// says on out what is stored of each. With yes it deletes them, and returns
// when nothing in PostgreSQL has them any more; a mast may serve meanwhile. It
// asks ward with the app's key, and deletes nobody whom ward does not say to
// be gone.
func EraseUsers(ctx context.Context, args []string, o Options, app string, ids []string, yes bool, out io.Writer) error {
	return offline(ctx, args, o, app, func(c *ioc.Container, events *appevents.Service, flags *appflags.Service) error {
		cfg, err := c.Resolve[Config]()
		if err != nil {
			return err
		}
		origin := cfg.wardOrigin()
		if origin == "" {
			return srv.UsageError(errors.New("asking ward takes ward.origin or auth.issuer in the configuration"))
		}
		key, err := wardKeyOf(ctx, c, app)
		if err != nil {
			return err
		}
		link, err := workload.New(cfg.Identity, "mast", slog.Default())
		if err != nil {
			return srv.UsageError(fmt.Errorf("identity: %w", err))
		}
		if err := tellUnread(ctx, flags, app, out); err != nil {
			return err
		}
		users := &stored{app: app, ids: ids, events: events, flags: flags}
		sweep := leavers.Sweep{
			Ward: origin, App: app, Key: key,
			IDs:      ids,
			Known:    users.known,
			Describe: users.describe,
			Delete: func(ctx context.Context, id string) (string, error) {
				what, err := users.describe(ctx, id)
				if err != nil {
					return "", err
				}
				_, err = events.EraseUser(ctx, app, id)
				return what, err
			},
			// Once for all of them, since it goes through all of the events.
			Finish: func(ctx context.Context) error {
				if _, err := events.EraseStored(ctx, math.MaxInt64); err != nil {
					return fmt.Errorf("the users are noted as deleted, and the serving mast goes on with it: %w", err)
				}
				return nil
			},
			Yes: yes,
			Out: out,
		}
		if link != nil {
			sweep.Client = link.HTTPClient("ward")
		}
		err = sweep.Run(ctx)
		if errors.Is(err, leavers.ErrUsage) {
			return srv.UsageError(err)
		}
		return err
	})
}

// wardKeyOf returns the key of app at ward.
func wardKeyOf(ctx context.Context, c *ioc.Container, app string) (string, error) {
	store, err := c.Resolve[*persistence.SettingsStore]()
	if err != nil {
		return "", err
	}
	keys, err := c.Resolve[*safe.Keyring]()
	if err != nil {
		return "", err
	}
	a, _, err := store.App(ctx, app)
	if err != nil {
		return "", err
	}
	key, err := a.OpenWardKey(keys)
	if err != nil {
		return "", srv.UsageError(fmt.Errorf("the key of %q at ward cannot be opened with the keys of [secrets]: enter it again in the console", app))
	}
	if key == "" {
		return "", srv.UsageError(fmt.Errorf("asking ward takes a secret key of %q at ward: enter one in the app's settings in the console", app))
	}
	return key, nil
}

// stored tells what mast has of the users of an app.
type stored struct {
	app    string
	ids    []string // those that the operator named
	events *appevents.Service
	flags  *appflags.Service

	loaded  bool
	records map[string]appevents.SubjectRecord
	rules   map[string]int // how many flag rules name a user
}

// load looks up the users that the operator named, or all. It does so at once,
// since each time goes through all of the app's events.
func (s *stored) load(ctx context.Context) error {
	if s.loaded {
		return nil
	}
	records, err := s.events.UserRecords(ctx, s.app, s.ids)
	if err != nil {
		return err
	}
	s.records, s.rules = map[string]appevents.SubjectRecord{}, map[string]int{}
	for _, r := range records {
		s.records[r.ID] = r
	}
	// Rules match countries and the like, too, which are nobody.
	named, err := s.flags.NamedSubjects(ctx, s.app, func(_ context.Context, subjects []string) (map[string]bool, error) {
		users := map[string]bool{}
		for _, id := range subjects {
			users[id] = leavers.IsID(id)
		}
		return users, nil
	})
	if err != nil {
		return err
	}
	for _, n := range named {
		s.rules[n.Subject]++
	}
	s.loaded = true
	return nil
}

// known returns the users that mast has something of and did not delete.
func (s *stored) known(ctx context.Context) ([]string, error) {
	all := stored{app: s.app, events: s.events, flags: s.flags}
	if len(s.ids) == 0 {
		all = *s
	}
	if err := all.load(ctx); err != nil {
		return nil, err
	}
	if len(s.ids) == 0 {
		*s = all
	}
	users := map[string]bool{}
	for id := range all.records {
		users[id] = true
	}
	for id := range all.rules {
		users[id] = true
	}
	ids := slices.Sorted(maps.Keys(users))
	deleted, err := s.events.Erased(ctx, s.app, ids)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ids, func(id string) bool { return deleted[id] || isMachine(id) }), nil
}

// isMachine reports whether id is of a machine of ward's. What mast has of one
// says nothing of a person, and it does not delete that.
func isMachine(id string) bool { return strings.HasPrefix(id, "machine_") }

// describe says what mast has of a user.
func (s *stored) describe(ctx context.Context, id string) (string, error) {
	if err := s.load(ctx); err != nil {
		return "", err
	}
	r, ok := s.records[id]
	rules := s.rules[id]
	if isMachine(id) {
		return "", leavers.ErrUnknown
	}
	if !ok && rules == 0 {
		deleted, err := s.events.Erased(ctx, s.app, []string{id})
		if err != nil {
			return "", err
		}
		if !deleted[id] {
			return "", leavers.ErrUnknown
		}
		return "what is left of them, deleted here before", nil
	}
	text := fmt.Sprintf("who they are in events: %d, and links to anonymous IDs: %d", r.Events, r.AnonymousIDs)
	if rules > 0 {
		text += fmt.Sprintf("; flag rules that name them, for you to change: %d", rules)
	}
	return text, nil
}

// UserStatus writes to out which deletions in app are under way, and which
// flag rules name a deleted user.
func UserStatus(ctx context.Context, args []string, o Options, app string, out io.Writer) error {
	return offline(ctx, args, o, app, func(_ *ioc.Container, events *appevents.Service, flags *appflags.Service) error {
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
	return tellUnread(ctx, flags, app, out)
}

// offline runs fn with services on the database of mast's configuration.
// Nothing listens, and no job runs.
func offline(ctx context.Context, args []string, o Options, app string, fn func(*ioc.Container, *appevents.Service, *appflags.Service) error) error {
	return assemble(ctx, args, o, func(c *ioc.Container) error {
		db, err := c.Resolve[*cask.DB]()
		if err != nil {
			return err
		}
		// The tables are the serving mast's to make.
		if _, err := db.Get[int](ctx, `SELECT count(*) FROM settings_revision`, cask.Args{}); err != nil {
			return fmt.Errorf("this version of mast has not started on the database: %w", err)
		}
		// An app that is turned off is served here: its users are deleted too.
		switch _, there, err := persistence.NewSettingsStore(db).App(ctx, app); {
		case err != nil:
			return err
		case !there:
			return srv.UsageError(fmt.Errorf("mast does not serve an app %q", app))
		}
		events, err := c.Resolve[*appevents.Service]()
		if err != nil {
			return err
		}
		flags, err := c.Resolve[*appflags.Service]()
		if err != nil {
			return err
		}
		return fn(c, events, flags)
	})
}
