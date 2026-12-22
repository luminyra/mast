package events

import (
	"context"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
)

const (
	defaultPage = 50
	maxPage     = 200
)

// newest comes before everything in a list.
var newest = Position{At: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}

// ListRecentEvents returns a page of stored events, the latest to occur
// first, and the token of the next page, empty on the last.
func (s *Service) ListRecentEvents(ctx context.Context, appID, env, name, subjectID, pageToken string, limit int) ([]domain.Event, string, error) {
	return page(pageToken, limit,
		func(before Position, n int) ([]domain.Event, error) {
			return s.store.ListRecentEvents(ctx, appID, env, name, subjectID, before, n)
		},
		func(e domain.Event) Position { return Position{e.OccurredAt, e.EventID} })
}

// ListIngestErrors returns a page of the events that mast did not take, the
// latest first, and the token of the next page, empty on the last.
func (s *Service) ListIngestErrors(ctx context.Context, appID, pageToken string, limit int) ([]domain.IngestError, string, error) {
	return page(pageToken, limit,
		func(before Position, n int) ([]domain.IngestError, error) {
			return s.store.ListIngestErrors(ctx, appID, before, n)
		},
		func(e domain.IngestError) Position { return Position{e.OccurredAt, e.ID} })
}

// ForgetIngestErrors deletes the records of events that were not taken
// longer ago than age.
func (s *Service) ForgetIngestErrors(ctx context.Context, age time.Duration) error {
	return s.store.DeleteIngestErrors(ctx, s.now().Add(-age))
}

func page[T any](token string, limit int, list func(Position, int) ([]T, error), at func(T) Position) ([]T, string, error) {
	before, err := parseToken(token)
	if err != nil {
		return nil, "", err
	}
	if limit <= 0 {
		limit = defaultPage
	}
	limit = min(limit, maxPage)
	// One more tells whether there is another page.
	items, err := list(before, limit+1)
	if err != nil || len(items) <= limit {
		return items, "", err
	}
	items = items[:limit]
	return items, at(items[limit-1]).token(), nil
}

func (p Position) token() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(p.At.UnixMicro(), 10) + " " + p.ID))
}

func parseToken(token string) (Position, error) {
	if token == "" {
		return newest, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	at, id, ok := strings.Cut(string(b), " ")
	micro, parse := strconv.ParseInt(at, 10, 64)
	if err != nil || !ok || parse != nil || domain.StripNUL(id) != id {
		return Position{}, fault.Invalid("invalid page_token", nil)
	}
	return Position{At: time.UnixMicro(micro).UTC(), ID: id}, nil
}
