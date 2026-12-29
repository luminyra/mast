package events

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/mast/event"
	domain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
)

const MaxBatchSize = 500

// IngestResult summarizes the outcome of a batch ingest request.
type IngestResult struct {
	Accepted     int
	Deduplicated int
	Rejected     int
	Errors       []string
}

// IngestBatch is the command input for backend event batch ingestion.
type IngestBatch struct {
	AppID        string
	Batch        []domain.Event
	ClientSentAt time.Time
}

// Validate checks app_id and batch size before checking rate limits or storage.
func (c IngestBatch) Validate() error { return validateBatch(c.AppID, len(c.Batch)) }

type ingestBatchHandler struct{ s *Service }

func (h ingestBatchHandler) Handle(ctx context.Context, c IngestBatch) (IngestResult, error) {
	if err := h.s.allow(ctx, LimitBackend, c.AppID, "", len(c.Batch)); err != nil {
		return IngestResult{}, err
	}
	return h.s.ingest(ctx, c.AppID, c.Batch, nil, c.ClientSentAt, origin{validate: domain.Event.ValidateReported})
}

// IngestBatch validates, redacts, deduplicates, persists, and optionally forwards
// a batch of events for appID. Invalid items are recorded in ingest_errors rather
// than failing valid siblings in the same batch, and so are those that claim to
// be of the platform.
func (s *Service) IngestBatch(ctx context.Context, appID string, batch []domain.Event, clientSentAt time.Time) (IngestResult, error) {
	return s.commands().ingestBatch.Handle(ctx, IngestBatch{AppID: appID, Batch: batch, ClientSentAt: clientSentAt})
}

// Reporter is who sends events of their own, from a browser or an app: a user
// and the organization they act in, as their access token says, or nobody
// known, when both are empty.
type Reporter struct {
	SubjectID string
	OrgID     string
	// Address is where nobody known sends from, by which they are limited.
	Address string
}

// key names r among those whose events are limited one by one.
func (r Reporter) key() string {
	if r.SubjectID != "" {
		return "user:" + r.SubjectID
	}
	return "address:" + r.Address
}

// IngestFrom is the command input for self-reported client/browser event ingestion.
type IngestFrom struct {
	AppID        string
	By           Reporter
	Batch        []domain.Event
	ClientSentAt time.Time
}

// Validate checks app_id and batch size before checking rate limits or storage.
func (c IngestFrom) Validate() error { return validateBatch(c.AppID, len(c.Batch)) }

type ingestFromHandler struct{ s *Service }

func (h ingestFromHandler) Handle(ctx context.Context, c IngestFrom) (IngestResult, error) {
	total := LimitVisitors
	if c.By.SubjectID != "" {
		total = LimitUsers
	}
	if err := h.s.allow(ctx, LimitClient, c.AppID, ":"+c.By.key(), len(c.Batch)); err != nil {
		return IngestResult{}, err
	}
	if err := h.s.allow(ctx, total, c.AppID, "", len(c.Batch)); err != nil {
		return IngestResult{}, err
	}
	batch := slices.Clone(c.Batch)
	refused := map[int]error{}
	for i := range batch {
		if err := c.By.sign(&batch[i]); err != nil {
			refused[i] = err
		}
	}
	by := c.By
	return h.s.ingest(ctx, c.AppID, batch, refused, c.ClientSentAt, origin{validate: domain.Event.ValidateClient, client: &by})
}

// IngestFrom is IngestBatch for what by reports of themselves. Events get by's
// subject and organization, and those that name another are rejected. They
// count towards limits of their own, so that they leave the backend's alone.
func (s *Service) IngestFrom(ctx context.Context, appID string, by Reporter, batch []domain.Event, clientSentAt time.Time) (IngestResult, error) {
	return s.commands().ingestFrom.Handle(ctx, IngestFrom{AppID: appID, By: by, Batch: batch, ClientSentAt: clientSentAt})
}

// sign puts r on ev, unless it names another.
func (r Reporter) sign(ev *domain.Event) error {
	for _, f := range []struct {
		name  string
		value *string
		own   string
	}{{"subject_id", &ev.SubjectID, r.SubjectID}, {"org_id", &ev.OrgID, r.OrgID}} {
		switch {
		case *f.value == "":
			*f.value = f.own
		case *f.value == f.own:
		case r.SubjectID == "":
			return fault.Invalid(f.name+" needs the access token of the user it is about", nil)
		default:
			return fault.Invalid(f.name+" must be that of the access token, or left out", nil)
		}
	}
	return nil
}

// allow counts n events towards limit, of the app or of one in it.
func (s *Service) allow(ctx context.Context, limit Limit, appID, one string, n int) error {
	if s.limiter == nil || appID == "" || n == 0 || n > MaxBatchSize {
		return nil
	}
	ok, err := s.limiter.Allow(ctx, limit, appID+one, n)
	if err == nil && !ok {
		err = fault.RateLimited("event ingest rate limit exceeded")
	}
	return err
}

// IngestPlatform is the command input for platform service event ingestion.
type IngestPlatform struct {
	AppID        string
	Batch        []domain.Event
	ClientSentAt time.Time
}

// Validate checks app_id and batch size before storage.
func (c IngestPlatform) Validate() error { return validateBatch(c.AppID, len(c.Batch)) }

type ingestPlatformHandler struct{ s *Service }

func (h ingestPlatformHandler) Handle(ctx context.Context, c IngestPlatform) (IngestResult, error) {
	return h.s.ingest(ctx, c.AppID, c.Batch, nil, c.ClientSentAt, origin{validate: domain.Event.Validate})
}

// IngestPlatform is IngestBatch for the events of the platform's own
// services. They do not count towards the app's limit, which an app that
// reports much would use up, and its payments would come late or never.
func (s *Service) IngestPlatform(ctx context.Context, appID string, batch []domain.Event, clientSentAt time.Time) (IngestResult, error) {
	return s.commands().ingestPlatform.Handle(ctx, IngestPlatform{AppID: appID, Batch: batch, ClientSentAt: clientSentAt})
}

// ForgetIngestErrors is the command input for deleting old ingest error records.
type ForgetIngestErrors struct {
	Age time.Duration
}

type forgetIngestErrorsHandler struct{ s *Service }

func (h forgetIngestErrorsHandler) Handle(ctx context.Context, c ForgetIngestErrors) (struct{}, error) {
	return struct{}{}, h.s.store.DeleteIngestErrors(ctx, h.s.now().Add(-c.Age))
}

// ForgetIngestErrors deletes the records of events that were not taken
// longer ago than age.
func (s *Service) ForgetIngestErrors(ctx context.Context, age time.Duration) error {
	_, err := s.commands().forgetIngestErrors.Handle(ctx, ForgetIngestErrors{Age: age})
	return err
}

func validateBatch(appID string, n int) error {
	if appID == "" {
		return fault.Invalid("app_id is required", nil)
	}
	if n > MaxBatchSize {
		return fault.Invalid(fmt.Sprintf("batch exceeds maximum size of %d events", MaxBatchSize), nil)
	}
	return nil
}

// origin is what kind of sender events are from.
type origin struct {
	validate func(domain.Event) error
	// client is who sends from a browser or an app, which anybody can pose
	// as. An anonymous ID from it is not taken for the user it is linked to:
	// whoever knows the ID could report in that user's name.
	client *Reporter
}

// ingest takes batch but for the events refused, by index, and those that
// from.validate or their schema rejects.
func (s *Service) ingest(ctx context.Context, appID string, batch []domain.Event, refused map[int]error, clientSentAt time.Time, from origin) (IngestResult, error) {
	if appID == "" {
		return IngestResult{}, fault.Invalid("app_id is required", nil)
	}
	if len(batch) == 0 {
		return IngestResult{}, nil
	}
	if len(batch) > MaxBatchSize {
		return IngestResult{}, fault.Invalid(fmt.Sprintf("batch exceeds maximum size of %d events", MaxBatchSize), nil)
	}

	now := s.now()
	var anonymous []string
	visitors := map[int]bool{} // events that a backend says are a visitor's
	if from.client == nil {
		batch = slices.Clone(batch)
		for i := range batch {
			ev := &batch[i]
			// A backend that evaluated a flag for an anonymous visitor reports
			// the exposure of that same subject. It is not of the user whom the
			// ID is linked to by then, who may be in another variant.
			if id, ok := strings.CutPrefix(ev.SubjectID, domain.AnonymousPrefix); ok && id != "" {
				ev.SubjectID, ev.AnonymousID = "", id
				visitors[i] = true
				continue
			}
			// PostgreSQL takes no NUL; such an event is rejected below.
			if ev.SubjectID == "" && ev.AnonymousID != "" && !strings.ContainsRune(ev.AnonymousID, 0) {
				anonymous = append(anonymous, ev.AnonymousID)
			}
		}
	}
	subjects := map[string]string{}
	if len(anonymous) > 0 {
		slices.Sort(anonymous)
		var err error
		if subjects, err = s.store.ResolveAliases(ctx, appID, slices.Compact(anonymous)); err != nil {
			return IngestResult{}, err
		}
	}

	schemaCache := map[string]*domain.Schema{}
	var (
		valid   = make([]domain.Event, 0, len(batch))
		bad     []rejected
		errMsgs []string
	)

	for i, ev := range batch {
		ev.AppID = appID
		if ev.Env == "" {
			ev.Env = domain.DefaultEnv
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
		ev.Redact()
		if ev.SubjectID == "" && !visitors[i] {
			ev.SubjectID = subjects[ev.AnonymousID]
		}

		err := refused[i]
		if err == nil {
			err = from.validate(ev)
		}
		if from.client != nil {
			ev = ev.FromClient(from.client.SubjectID)
		}
		if err != nil {
			reason := err.Error()
			record, idErr := s.makeIngestError(appID, ev, reason, now)
			if idErr != nil {
				return IngestResult{}, idErr
			}
			bad = append(bad, rejected{ev, record})
			errMsgs = append(errMsgs, fmt.Sprintf("events[%d]: %v", i, reason))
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
				reason := err.Error()
				record, idErr := s.makeIngestError(appID, ev, reason, now)
				if idErr != nil {
					return IngestResult{}, idErr
				}
				bad = append(bad, rejected{ev, record})
				errMsgs = append(errMsgs, fmt.Sprintf("events[%d]: %v", i, reason))
				continue
			}
		}
		valid = append(valid, ev)
	}

	var res IngestResult
	err := s.store.Tx(ctx, func(ctx context.Context) error {
		res = IngestResult{}
		valid, bad, err := s.withoutErased(ctx, appID, valid, bad)
		if err != nil {
			return err
		}
		if n := len(batch) - len(valid) - len(bad); n > 0 {
			res.Errors = append(res.Errors, fmt.Sprintf("%d events are of deleted users", n))
		}
		if len(valid) > 0 {
			inserted, err := s.store.InsertEvents(ctx, valid)
			if err != nil {
				return err
			}
			res.Accepted = len(inserted)
			res.Deduplicated = len(valid) - len(inserted)
			if s.publisher != nil && len(inserted) > 0 {
				if err := s.publisher.PublishEventsIngested(ctx, ingestedData(inserted)); err != nil {
					return err
				}
			}
		}
		if len(bad) > 0 {
			records := make([]domain.IngestError, len(bad))
			for i, r := range bad {
				records[i] = r.record
			}
			if err := s.store.RecordIngestErrors(ctx, records); err != nil {
				return err
			}
		}
		res.Rejected = len(batch) - len(valid)
		res.Errors = append(slices.Clone(errMsgs), res.Errors...)
		return nil
	})
	return res, err
}

// rejected is an event that is not taken, and what is recorded of it.
type rejected struct {
	event  domain.Event
	record domain.IngestError
}

// withoutErased returns valid and bad without the events of deleted users,
// and without those of their anonymous IDs that occurred up to the end of the
// hour of the deletion: they come late, or again, and would bring back what
// was deleted. No user is
// deleted from now until the transaction ends.
func (s *Service) withoutErased(ctx context.Context, appID string, valid []domain.Event, bad []rejected) ([]domain.Event, []rejected, error) {
	if err := s.store.LockIdentities(ctx, appID, false); err != nil {
		return nil, nil, err
	}
	var users, visitors []string
	add := func(ev domain.Event) {
		if ev.SubjectID == "" {
			// It may be a user's ID in the wrong field.
			visitors = append(visitors, ev.AnonymousID)
			users = append(users, ev.AnonymousID)
			return
		}
		users = append(users, ev.SubjectID)
	}
	for _, ev := range valid {
		add(ev)
	}
	for _, r := range bad {
		add(r.event)
	}
	slices.Sort(users)
	slices.Sort(visitors)
	erasedUsers, erasedVisitors, err := s.store.ErasedIdentities(ctx, appID, slices.Compact(users), slices.Compact(visitors))
	if err != nil || len(erasedUsers)+len(erasedVisitors) == 0 {
		return valid, bad, err
	}
	erased := func(ev domain.Event) bool {
		if ev.SubjectID != "" {
			return erasedUsers[ev.SubjectID]
		}
		until, visitor := erasedVisitors[ev.AnonymousID]
		return erasedUsers[ev.AnonymousID] || visitor && !ev.OccurredAt.After(until)
	}
	// Copies, for the transaction may run again.
	valid = slices.DeleteFunc(slices.Clone(valid), erased)
	bad = slices.DeleteFunc(slices.Clone(bad), func(r rejected) bool { return erased(r.event) })
	return valid, bad, nil
}

func ingestedData(events []domain.Event) []event.EventIngestedData {
	out := make([]event.EventIngestedData, len(events))
	for i, ev := range events {
		user := ev.SubjectID
		if strings.HasPrefix(user, "system:") || strings.HasPrefix(user, domain.ErasedPrefix) {
			user = ""
		}
		out[i] = event.EventIngestedData{
			EventID:     ev.EventID,
			AppID:       ev.AppID,
			UserID:      user,
			Env:         ev.Env,
			Name:        ev.Name,
			SubjectID:   ev.SubjectID,
			AnonymousID: ev.AnonymousID,
			OrgID:       ev.OrgID,
			Source:      ev.Source,
			Value:       ev.Value,
			Properties:  ev.Properties,
			OccurredAt:  ev.OccurredAt,
		}
	}
	return out
}

func (s *Service) makeIngestError(appID string, ev domain.Event, reason string, now time.Time) (domain.IngestError, error) {
	id, err := s.ids.Next()
	if err != nil {
		return domain.IngestError{}, fmt.Errorf("create ingest error ID: %w", err)
	}
	payload, err := json.Marshal(ev.Properties)
	if err != nil {
		payload = []byte("{}")
	}
	return domain.IngestError{
		ID:          id,
		AppID:       appID,
		EventID:     domain.StripNUL(ev.EventID),
		EventName:   domain.StripNUL(ev.Name),
		Reason:      domain.StripNUL(reason),
		PayloadJSON: string(payload),
		OccurredAt:  now,
	}, nil
}
