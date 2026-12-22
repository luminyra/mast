package events

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
)

// ArchiveBefore exports raw events older than before as gzipped JSONL files
// partitioned by app and date (`<app>/dt=<YYYY-MM-DD>/<ts>.jsonl.gz`) to silo
// and prunes the archived rows from PostgreSQL.
func (s *Service) ArchiveBefore(ctx context.Context, before time.Time, batchSize int) (int, error) {
	if s.archive == nil {
		return 0, nil
	}
	if batchSize <= 0 {
		batchSize = 1000
	}
	rows, err := s.store.ListArchiveBatch(ctx, before, batchSize)
	if err != nil || len(rows) == 0 {
		return 0, err
	}

	type groupKey struct {
		app  string
		date string
	}
	groups := map[groupKey][]domain.Event{}
	for _, ev := range rows {
		gk := groupKey{app: ev.AppID, date: ev.OccurredAt.UTC().Format("2006-01-02")}
		groups[gk] = append(groups[gk], ev)
	}

	archived := 0
	for gk, list := range groups {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		enc := json.NewEncoder(gz)
		ids := make([]string, 0, len(list))
		for _, ev := range list {
			if err := enc.Encode(ev); err != nil {
				_ = gz.Close()
				return archived, err
			}
			ids = append(ids, ev.EventID)
		}
		if err := gz.Close(); err != nil {
			return archived, err
		}
		key := fmt.Sprintf("events/%s/dt=%s/%d.jsonl.gz", gk.app, gk.date, s.now().UnixNano())
		if err := s.archive.PutObject(ctx, key, "application/gzip", bytes.NewReader(buf.Bytes()), int64(buf.Len())); err != nil {
			return archived, err
		}
		if err := s.store.DeleteArchivedEvents(ctx, gk.app, ids); err != nil {
			return archived, err
		}
		archived += len(ids)
	}
	return archived, nil
}
