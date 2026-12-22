package events

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// maxSeriesLag is how far the metric series may be behind for events to be
// archived: further, and they are working off a backlog.
const maxSeriesLag = 48 * time.Hour

// ArchiveBefore moves raw events that occurred before the UTC day of before
// from PostgreSQL to the archive, except those that an experiment which has
// not ended is measured by. They are written batchSize at a time as gzipped
// JSON lines, one object for each app and day of a batch:
// `events/<app>/dt=<YYYY-MM-DD>/<digest>.jsonl.gz`.
func (s *Service) ArchiveBefore(ctx context.Context, before time.Time, batchSize int) (int, error) {
	if s.archive == nil {
		return 0, nil
	}
	// The metric series may have yet to count what would go.
	if counted, err := s.store.CountedTo(ctx); err != nil || counted.Before(s.now().Add(-maxSeriesLag)) {
		return 0, err
	}
	// Whole days, so that a day's metrics are never counted again from what
	// is left of it.
	before = before.UTC().Truncate(24 * time.Hour)
	if err := s.store.StartArchive(ctx, before); err != nil {
		return 0, err
	}
	archived := 0
	var last domain.Event
	for {
		batch, err := s.store.ListArchiveBatch(ctx, before, last, batchSize)
		if err != nil || len(batch) == 0 {
			return archived, err
		}
		last = batch[len(batch)-1]

		type partition struct{ app, day string }
		parts := map[partition][]domain.Event{}
		for _, ev := range batch {
			p := partition{app: ev.AppID, day: ev.OccurredAt.UTC().Format(time.DateOnly)}
			parts[p] = append(parts[p], ev)
		}
		for p, list := range parts {
			if err := s.archivePart(ctx, p.app, p.day, list); err != nil {
				return archived, err
			}
			archived += len(list)
		}
		if len(batch) < batchSize {
			return archived, nil
		}
	}
}

// archivePart writes list, then deletes it. The object is named after the
// events in it, so when they could not be deleted the next run writes the
// same one again rather than another copy.
func (s *Service) archivePart(ctx context.Context, app, day string, list []domain.Event) error {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	enc := json.NewEncoder(gz)
	digest := sha256.New()
	ids := make([]string, 0, len(list))
	for _, ev := range list {
		if err := enc.Encode(ev); err != nil {
			return err
		}
		_, _ = io.WriteString(digest, ev.EventID+"\n")
		ids = append(ids, ev.EventID)
	}
	if err := gz.Close(); err != nil {
		return err
	}
	key := "events/" + app + "/dt=" + day + "/" + hex.EncodeToString(digest.Sum(nil)[:16]) + ".jsonl.gz"
	if err := s.archive.PutObject(ctx, key, "application/gzip", &buf, int64(buf.Len())); err != nil {
		return err
	}
	return s.store.DeleteArchivedEvents(ctx, app, ids)
}
