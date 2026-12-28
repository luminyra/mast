package events

import (
	"context"
	"strings"
)

// emptyBatch is how many rows of a deleted app go at a time.
const emptyBatch = 1000

// EmptyApp is the command input for deleting stored data of a deleted app.
type EmptyApp struct {
	App string
}

type emptyAppHandler struct{ s *Service }

func (h emptyAppHandler) Handle(ctx context.Context, c EmptyApp) (struct{}, error) {
	if c.App == "" {
		return struct{}{}, nil
	}
	for {
		if n, err := h.s.store.EmptyApp(ctx, c.App, emptyBatch); err != nil || n == 0 {
			return struct{}{}, err
		}
	}
}

// EmptyApp deletes everything that is stored of an app that was deleted: its flags,
// experiments, schemas, events and series. It does nothing to an app that mast
// serves. A run that ends early leaves the rest to the next. What of it is in the
// archive goes with EmptyArchive.
func (s *Service) EmptyApp(ctx context.Context, app string) error {
	_, err := s.commands().emptyApp.Handle(ctx, EmptyApp{App: app})
	return err
}

// EmptyArchive is the command input for deleting archived event objects of
// deleted apps.
type EmptyArchive struct {
	Apps []string
}

type emptyArchiveHandler struct{ s *Service }

func (h emptyArchiveHandler) Handle(ctx context.Context, c EmptyArchive) (int, error) {
	if h.s.archive == nil {
		return 0, nil
	}
	n := 0
	for _, app := range c.Apps {
		if app == "" || strings.Contains(app, "/") {
			continue
		}
		var keys []string
		for key, err := range h.s.archive.ListObjects(ctx, "events/"+app+"/", "") {
			if err != nil {
				return n, err
			}
			if strings.HasSuffix(key, archiveSuffix) { // else not of mast
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			if err := h.s.archive.DeleteObject(ctx, key); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// EmptyArchive deletes the archived events of apps that were deleted, and returns
// how many objects it did. It must not run beside ArchiveBefore or EraseArchived,
// which could write one of them again.
func (s *Service) EmptyArchive(ctx context.Context, apps []string) (int, error) {
	return s.commands().emptyArchive.Handle(ctx, EmptyArchive{Apps: apps})
}
