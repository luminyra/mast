package events

import (
	"context"
	"strings"
)

// emptyBatch is how many rows of a deleted app go at a time.
const emptyBatch = 1000

// EmptyApp deletes everything that is stored of an app that was deleted: its flags,
// experiments, schemas, events and series. It does nothing to an app that mast
// serves. A run that ends early leaves the rest to the next. What of it is in the
// archive goes with EmptyArchive.
func (s *Service) EmptyApp(ctx context.Context, app string) error {
	if app == "" {
		return nil
	}
	for {
		if n, err := s.store.EmptyApp(ctx, app, emptyBatch); err != nil || n == 0 {
			return err
		}
	}
}

// EmptyArchive deletes the archived events of apps that were deleted, and returns
// how many objects it did. It must not run beside ArchiveBefore or EraseArchived,
// which could write one of them again.
func (s *Service) EmptyArchive(ctx context.Context, apps []string) (int, error) {
	if s.archive == nil {
		return 0, nil
	}
	n := 0
	for _, app := range apps {
		if app == "" || strings.Contains(app, "/") {
			continue
		}
		var keys []string
		for key, err := range s.archive.ListObjects(ctx, "events/"+app+"/", "") {
			if err != nil {
				return n, err
			}
			if strings.HasSuffix(key, archiveSuffix) { // else not of mast
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			if err := s.archive.DeleteObject(ctx, key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
