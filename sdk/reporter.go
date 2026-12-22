package mast

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/vane"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ReporterConfig tunes asynchronous batched event reporting.
type ReporterConfig struct {
	AppID         string
	Env           string
	Source        string
	BatchSize     int
	FlushInterval time.Duration
	MaxBuffer     int
	Logger        *slog.Logger
}

// TrackEvent is a custom business event enqueued via Reporter.Track.
type TrackEvent struct {
	EventID     string
	Name        string
	SubjectID   string
	AnonymousID string
	OrgID       string
	Value       *float64
	Properties  map[string]any
	OccurredAt  time.Time
}

// Reporter buffers exposure and business events in memory and flushes them in
// batches to mast without blocking request hot paths.
type Reporter struct {
	client *Client
	cfg    ReporterConfig

	mu      sync.Mutex
	buf     []*mastv1.EventInput
	flushCh chan struct{}
}

// NewReporter creates an asynchronous batched Reporter.
func NewReporter(client *Client, cfg ReporterConfig) *Reporter {
	if cfg.Env == "" {
		cfg.Env = "prod"
	}
	if cfg.Source == "" {
		cfg.Source = "sdk"
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = 2 * time.Second
	}
	if cfg.MaxBuffer <= 0 {
		cfg.MaxBuffer = 10000
	}
	return &Reporter{
		client:  client,
		cfg:     cfg,
		flushCh: make(chan struct{}, 1),
	}
}

// Observe fits vane.Options.Observe: every evaluated flag emits a $mast.exposure
// event asynchronously without allocating on I/O in the caller's goroutine.
func (r *Reporter) Observe(ctx context.Context, e vane.Evaluation) {
	if e.Variant == "" {
		return
	}
	caller, _ := vane.FromContext(ctx)
	if caller.Subject == "" {
		return
	}
	r.Track(TrackEvent{
		Name:      "$mast.exposure",
		SubjectID: caller.Subject,
		OrgID:     caller.Org,
		Properties: map[string]any{
			"flag":    e.Key,
			"variant": e.Variant,
			"reason":  e.Reason.String(),
			"rule":    e.Rule,
			"bucket":  e.Bucket,
		},
		OccurredAt: time.Now().UTC(),
	})
}

// Track enqueues a business event for background batch delivery.
func (r *Reporter) Track(ev TrackEvent) {
	if ev.Name == "" {
		return
	}
	occ := ev.OccurredAt
	if occ.IsZero() {
		occ = time.Now().UTC()
	}
	var propsJSON string
	if len(ev.Properties) > 0 {
		b, _ := json.Marshal(ev.Properties)
		propsJSON = string(b)
	}
	var val float64
	hasVal := false
	if ev.Value != nil {
		val = *ev.Value
		hasVal = true
	}
	in := &mastv1.EventInput{
		EventId:        ev.EventID,
		Name:           ev.Name,
		Env:            r.cfg.Env,
		SubjectId:      ev.SubjectID,
		AnonymousId:    ev.AnonymousID,
		OrgId:          ev.OrgID,
		Source:         r.cfg.Source,
		Value:          val,
		HasValue:       hasVal,
		PropertiesJson: propsJSON,
		OccurredAt:     timestamppb.New(occ),
	}

	r.mu.Lock()
	if len(r.buf) >= r.cfg.MaxBuffer {
		r.buf = r.buf[1:]
	}
	r.buf = append(r.buf, in)
	shouldFlush := len(r.buf) >= r.cfg.BatchSize
	r.mu.Unlock()

	if shouldFlush {
		select {
		case r.flushCh <- struct{}{}:
		default:
		}
	}
}

// Alias links a pre-login anonymous_id to a ward subject_id immediately.
func (r *Reporter) Alias(ctx context.Context, anonymousID, subjectID string) error {
	_, err := r.client.Events.AliasIdentity(ctx, &mastv1.AliasIdentityRequest{
		AppId:       r.cfg.AppID,
		AnonymousId: anonymousID,
		SubjectId:   subjectID,
	})
	return err
}

// Flush sends all buffered events immediately.
func (r *Reporter) Flush(ctx context.Context) error {
	for {
		r.mu.Lock()
		if len(r.buf) == 0 {
			r.mu.Unlock()
			return nil
		}
		n := min(len(r.buf), r.cfg.BatchSize)
		batch := make([]*mastv1.EventInput, n)
		copy(batch, r.buf[:n])
		r.buf = r.buf[n:]
		r.mu.Unlock()

		_, err := r.client.Events.IngestEvents(ctx, &mastv1.IngestEventsRequest{
			AppId:  r.cfg.AppID,
			Events: batch,
			SentAt: timestamppb.New(time.Now().UTC()),
		})
		if err != nil {
			return err
		}
	}
}

// Run flushes periodically and drains remaining events when ctx ends. Fits srv.Worker.
func (r *Reporter) Run(ctx context.Context) error {
	log := r.cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	ticker := time.NewTicker(r.cfg.FlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = r.Flush(drainCtx)
			return nil
		case <-ticker.C:
			if err := r.Flush(ctx); err != nil {
				log.WarnContext(ctx, "mast event flush failed", slog.Any("error", err))
			}
		case <-r.flushCh:
			if err := r.Flush(ctx); err != nil {
				log.WarnContext(ctx, "mast event flush failed", slog.Any("error", err))
			}
		}
	}
}
