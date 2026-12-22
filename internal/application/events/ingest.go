package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/luminyra/mast/api/event"
	domain "github.com/luminyra/mast/internal/domain/events"
)

const MaxBatchSize = 500

// IngestResult summarizes the outcome of a batch ingest request.
type IngestResult struct {
	Accepted     int
	Deduplicated int
	Rejected     int
	Errors       []string
}

// IngestBatch validates, redacts, deduplicates, persists, and optionally forwards
// a batch of events for appID. Invalid items are recorded in ingest_errors rather
// than failing valid siblings in the same batch.
func (s *Service) IngestBatch(ctx context.Context, appID string, batch []domain.Event, clientSentAt time.Time) (IngestResult, error) {
	if appID == "" {
		return IngestResult{}, domain.ErrInvalid("app_id is required", nil)
	}
	if len(batch) == 0 {
		return IngestResult{}, nil
	}
	if len(batch) > MaxBatchSize {
		return IngestResult{}, domain.ErrInvalid(fmt.Sprintf("batch exceeds maximum size of %d events", MaxBatchSize), nil)
	}
	if s.limiter != nil {
		ok, err := s.limiter.Allow(ctx, "ingest:"+appID, len(batch))
		if err != nil {
			return IngestResult{}, err
		}
		if !ok {
			return IngestResult{}, domain.ErrRateLimited("event ingest rate limit exceeded")
		}
	}

	now := s.now()
	schemaCache := map[string]*domain.Schema{}
	var (
		valid   = make([]domain.Event, 0, len(batch))
		bad     []domain.IngestError
		errMsgs []string
	)

	for i, ev := range batch {
		ev.AppID = appID
		if ev.Env == "" {
			ev.Env = "prod"
		}
		if ev.EventID == "" {
			id, err := s.ids.Next()
			if err != nil {
				return IngestResult{}, err
			}
			ev.EventID = id
		}
		ev.ReceivedAt = now
		ev.OccurredAt = domain.NormalizeTimestamp(ev.OccurredAt, clientSentAt, now)
		ev.Properties = domain.RedactProperties(ev.Properties)

		// Resolve anonymous_id -> subject_id if already aliased.
		if ev.SubjectID == "" && ev.AnonymousID != "" {
			if subj, ok, err := s.store.ResolveAlias(ctx, appID, ev.AnonymousID); err == nil && ok {
				ev.SubjectID = subj
			}
		}

		if err := ev.Validate(); err != nil {
			bad = append(bad, s.makeIngestError(appID, ev, err.Error(), now))
			errMsgs = append(errMsgs, fmt.Sprintf("events[%d]: %v", i, err))
			continue
		}

		// Validate against registered schema (if one exists for this event name).
		sc, cached := schemaCache[ev.Name]
		if !cached {
			found, ok, err := s.store.GetSchema(ctx, appID, ev.Name)
			if err != nil {
				return IngestResult{}, err
			}
			if ok {
				sc = &found
			}
			schemaCache[ev.Name] = sc
		}
		if sc != nil {
			if err := sc.ValidateProperties(ev.Properties); err != nil {
				bad = append(bad, s.makeIngestError(appID, ev, err.Error(), now))
				errMsgs = append(errMsgs, fmt.Sprintf("events[%d]: %v", i, err))
				continue
			}
		}
		valid = append(valid, ev)
	}

	var res IngestResult
	res.Rejected = len(bad)
	res.Errors = errMsgs

	err := s.store.Tx(ctx, func(ctx context.Context) error {
		if len(valid) > 0 {
			acc, dup, err := s.store.InsertEvents(ctx, valid)
			if err != nil {
				return err
			}
			res.Accepted = acc
			res.Deduplicated = dup
			if s.publisher != nil && acc > 0 {
				for _, ev := range valid {
					if err := s.publisher.PublishEventIngested(ctx, event.EventIngestedData{
						EventID:     ev.EventID,
						AppID:       ev.AppID,
						Env:         ev.Env,
						Name:        ev.Name,
						SubjectID:   ev.SubjectID,
						AnonymousID: ev.AnonymousID,
						OrgID:       ev.OrgID,
						Source:      ev.Source,
						Value:       ev.Value,
						Properties:  ev.Properties,
						OccurredAt:  ev.OccurredAt,
					}); err != nil {
						return err
					}
				}
			}
		}
		if len(bad) > 0 {
			if err := s.store.RecordIngestErrors(ctx, bad); err != nil {
				return err
			}
		}
		return nil
	})
	return res, err
}

func (s *Service) makeIngestError(appID string, ev domain.Event, reason string, now time.Time) domain.IngestError {
	id, _ := s.ids.Next()
	payload, err := json.Marshal(ev.Properties)
	if err != nil {
		payload = []byte("{}")
	}
	return domain.IngestError{
		ID:          id,
		AppID:       appID,
		EventID:     ev.EventID,
		EventName:   ev.Name,
		Reason:      reason,
		PayloadJSON: string(payload),
		OccurredAt:  now,
	}
}
