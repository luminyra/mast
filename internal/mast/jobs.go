package mast

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/mast/internal/adapter/persistence"
	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/resil"
	"github.com/luminyra/tick"
)

// newScheduler runs jobs, each occurrence on one replica alone and none
// while the one before it still runs on any. The outbox's _dedup table holds
// which replica runs one.
func newScheduler(box *outbox.Outbox, logger *slog.Logger, jobs []tick.Job) *tick.Scheduler {
	s := &tick.Scheduler{Location: time.UTC, Claimer: box.Claimer(), Logger: logger}
	for _, job := range jobs {
		job.Overlap = tick.Skip
		s.Add(job)
	}
	return s
}

// jobs are what mast does on a schedule. Every job has a timeout: it is how
// long the job stays with a replica that crashed.
func jobs(cfg Config, db *cask.DB, flags *appflags.Service, events *appevents.Service, set *settings.Service, counters *resil.SQLCounterStore, logger *slog.Logger) []tick.Job {
	list := []tick.Job{
		{
			Name: "rollup.hour", Schedule: tick.Every(cfg.Rollup.Every), Timeout: 5 * time.Minute,
			Run: func(ctx context.Context) error { return events.RollUp(ctx, domain.GranularityHour) },
		},
		{
			Name: "rollup.day", Schedule: tick.Every(cfg.Rollup.DayEvery), Timeout: 15 * time.Minute,
			Run: func(ctx context.Context) error { return events.RollUp(ctx, domain.GranularityDay) },
		},
		{
			Name: "cleanup", Schedule: tick.Every(10 * time.Minute), Timeout: 5 * time.Minute,
			Run: func(ctx context.Context) error {
				_, err := counters.DeleteExpired(ctx)
				// The event relay removes old claims too, but runs only with
				// events.enabled.
				_, claims := db.Exec(ctx, `DELETE FROM `+persistence.OutboxTable+`_dedup WHERE expires <= @now`, cask.Args{"now": time.Now().UnixNano()})
				return errors.Join(err, claims, flags.ExpireInstances(ctx), events.ForgetIngestErrors(ctx, cfg.Retention.RejectedEvents), events.ForgetErased(ctx), emptyApps(ctx, events, set))
			},
		},
	}
	list = append(list, tick.Job{
		Name: "erase", Schedule: tick.Every(10 * time.Second), Timeout: 15 * time.Minute,
		Run: func(ctx context.Context) error {
			n, err := events.EraseStored(ctx, 10*time.Minute)
			if n > 0 {
				logger.InfoContext(ctx, "took deleted users out of the stored events", slog.Int("users", n))
			}
			return err
		},
	})
	if cfg.Archive.Enabled {
		erase := func(ctx context.Context) error {
			n, err := events.EraseArchived(ctx, cfg.Archive.EraseEvery, 30*time.Minute)
			if n > 0 {
				logger.InfoContext(ctx, "took deleted users out of the archive", slog.Int("users", n))
			}
			return err
		}
		list = append(list, tick.Job{
			Name: "archive", Schedule: tick.Every(cfg.Archive.Every), Timeout: time.Hour,
			// One job, since neither may run beside the other.
			Run: func(ctx context.Context) error {
				// An hour more, for the last count of a day to be over.
				n, err := events.ArchiveBefore(ctx, time.Now().Add(-cfg.Archive.HotMaxAge-time.Hour), cfg.Archive.BatchSize)
				if n > 0 {
					logger.InfoContext(ctx, "archived cold events", slog.Int("count", n))
				}
				if errors.Is(err, appevents.ErrSeriesBehind) {
					logger.WarnContext(ctx, "nothing archived until the rollups catch up", slog.Any("error", err))
					err = nil
				}
				gone, listed := deletedApps(ctx, set)
				objects, emptied := events.EmptyArchive(ctx, gone)
				if objects > 0 {
					logger.InfoContext(ctx, "deleted the archive of deleted apps", slog.Int("objects", objects))
				}
				return errors.Join(err, listed, emptied, erase(ctx))
			},
		})
	}
	return list
}

// emptyApps deletes what is stored of deleted apps: what a replica took of one
// before it heard that the app is gone, or what a failure left.
func emptyApps(ctx context.Context, events *appevents.Service, set *settings.Service) error {
	gone, err := deletedApps(ctx, set)
	for _, app := range gone {
		err = errors.Join(err, events.EmptyApp(ctx, app))
	}
	return err
}
