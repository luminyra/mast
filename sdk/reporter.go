package mast

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/vane"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxBatch       = 500      // events that mast takes at once
	maxBatchBytes  = 3 << 20  // within the 4 MiB that a gRPC server reads
	maxEventBytes  = 1 << 20  // of one event
	maxBufferBytes = 32 << 20 // of all that wait
	maxExposures   = 100_000  // remembered as reported
	sendTimeout    = 30 * time.Second
)

// ReporterConfig tunes asynchronous batched event reporting.
type ReporterConfig struct {
	AppID  string
	Env    string
	Source string
	// BatchSize is how many events are sent at once, 100 by default and 500
	// at most.
	BatchSize int
	// FlushInterval is how often events are sent, 2 seconds by default. A
	// full batch is sent at once, unless the last one failed.
	FlushInterval time.Duration
	// MaxBuffer is how many events wait at most, 10,000 by default. They
	// also take 32 MiB at most. An event that finds no room is dropped.
	MaxBuffer int
	// ExposureInterval is how long Observe takes to report the same variant
	// of a flag for the same user again, an hour by default. An experiment
	// counts users from the first exposure after it starts, so one who was
	// just reported joins it up to that much later.
	ExposureInterval time.Duration
	Logger           *slog.Logger
}

// TrackEvent is a custom business event enqueued via Reporter.Track.
type TrackEvent struct {
	// EventID identifies the event: mast counts one that it is sent twice
	// once. Empty makes one.
	EventID     string
	Name        string
	SubjectID   string
	AnonymousID string
	OrgID       string
	Value       *float64
	Properties  map[string]any
	OccurredAt  time.Time
}

// Reporter buffers exposure and business events in memory and sends them to
// mast in batches without blocking request hot paths. An event leaves the
// buffer once mast has it.
type Reporter struct {
	client  *Client
	cfg     ReporterConfig
	id      string // starts the IDs of this reporter's events
	seq     atomic.Uint64
	dropped atomic.Uint64
	flushCh chan struct{}

	flushing sync.Mutex // held while sending

	mu    sync.Mutex
	buf   []queued
	bytes int

	exposures exposures
}

type queued struct {
	event *mastv1.EventInput
	size  int
}

// NewReporter creates an asynchronous batched Reporter.
func NewReporter(client *Client, cfg ReporterConfig) *Reporter {
	cfg.AppID = text(cfg.AppID)
	cfg.Env = text(cmp.Or(cfg.Env, "prod"))
	cfg.Source = text(cmp.Or(cfg.Source, "sdk"))
	cfg.Logger = cmp.Or(cfg.Logger, slog.Default())
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	cfg.BatchSize = min(cfg.BatchSize, maxBatch)
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = 2 * time.Second
	}
	if cfg.MaxBuffer <= 0 {
		cfg.MaxBuffer = 10000
	}
	if cfg.ExposureInterval <= 0 {
		cfg.ExposureInterval = time.Hour
	}
	return &Reporter{
		client:    client,
		cfg:       cfg,
		id:        rand.Text() + "-",
		flushCh:   make(chan struct{}, 1),
		exposures: exposures{interval: cfg.ExposureInterval},
	}
}

// text returns s as gRPC can send it: a string that is not UTF-8 fails the
// whole request it is in.
func text(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// Dropped returns how many events were lost: those that found the buffer
// full, are too large, or that mast refused for good.
func (r *Reporter) Dropped() uint64 { return r.dropped.Load() }

// Observe fits vane.Options.Observe: it reports that a user was served a
// variant of a flag, as a $mast.exposure event, once every ExposureInterval.
func (r *Reporter) Observe(ctx context.Context, e vane.Evaluation) {
	if e.Variant == "" {
		return
	}
	caller, _ := vane.FromContext(ctx)
	if caller.Subject == "" {
		return
	}
	now := time.Now().UTC()
	seen := exposure{e.Key, e.Variant, caller.Subject}
	if !r.exposures.add(seen, now) {
		return
	}
	if !r.enqueue(TrackEvent{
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
		OccurredAt: now,
	}) {
		r.exposures.forget(seen)
	}
}

// Track enqueues a business event for background batch delivery.
func (r *Reporter) Track(ev TrackEvent) {
	if ev.Name != "" {
		r.enqueue(ev)
	}
}

// enqueue reports whether ev found room.
func (r *Reporter) enqueue(ev TrackEvent) bool {
	if ev.EventID == "" {
		ev.EventID = r.id + strconv.FormatUint(r.seq.Add(1), 36)
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	in := &mastv1.EventInput{
		EventId:     text(ev.EventID),
		Name:        text(ev.Name),
		Env:         r.cfg.Env,
		SubjectId:   text(ev.SubjectID),
		AnonymousId: text(ev.AnonymousID),
		OrgId:       text(ev.OrgID),
		Source:      r.cfg.Source,
		OccurredAt:  timestamppb.New(ev.OccurredAt),
	}
	if len(ev.Properties) > 0 {
		b, err := json.Marshal(ev.Properties)
		if err != nil {
			r.cfg.Logger.Error("mast event has properties that are not JSON; it is dropped", slog.String("name", ev.Name), slog.Any("error", err))
			r.dropped.Add(1)
			return false
		}
		in.PropertiesJson = text(string(b))
	}
	if ev.Value != nil {
		in.Value, in.HasValue = *ev.Value, true
	}
	size := proto.Size(in)

	r.mu.Lock()
	fits := size <= maxEventBytes && len(r.buf) < r.cfg.MaxBuffer && r.bytes+size <= maxBufferBytes
	if fits {
		r.buf = append(r.buf, queued{in, size})
		r.bytes += size
	}
	full := len(r.buf) >= r.cfg.BatchSize
	r.mu.Unlock()
	if !fits {
		r.dropped.Add(1)
	}
	if full {
		select {
		case r.flushCh <- struct{}{}:
		default:
		}
	}
	return fits
}

// Alias links a pre-login anonymous_id to a ward subject_id immediately: what
// mast got under it until then counts as the subject's.
func (r *Reporter) Alias(ctx context.Context, anonymousID, subjectID string) error {
	_, err := r.client.Events.AliasIdentity(ctx, &mastv1.AliasIdentityRequest{
		AppId:       r.cfg.AppID,
		AnonymousId: text(anonymousID),
		SubjectId:   text(subjectID),
	})
	return err
}

// Flush sends all buffered events now. Those it could not send stay, to be
// sent again under the same IDs. One that can never be sent, or that mast
// refuses for good, is dropped.
func (r *Reporter) Flush(ctx context.Context) error {
	r.flushing.Lock()
	defer r.flushing.Unlock()
	limit := r.cfg.BatchSize
	for {
		batch := r.next(limit)
		if len(batch) == 0 {
			return nil
		}
		err := r.send(ctx, batch)
		switch {
		case err == nil:
			limit = min(2*limit, r.cfg.BatchSize)
		case !permanent(err, batch):
			return err
		case len(batch) > 1:
			// One event fails all of them: halve the batch until it is alone.
			limit = len(batch) / 2
			continue
		default:
			r.dropped.Add(1)
			r.cfg.Logger.ErrorContext(ctx, "mast event cannot be sent; it is dropped",
				slog.String("name", batch[0].GetName()), slog.String("event_id", batch[0].GetEventId()), slog.Any("error", err))
		}
		r.sent(len(batch))
	}
}

// permanent reports whether batch would fail with err again: mast refused
// it, or it cannot leave this process. The latter has the code of mast's own
// internal errors, which pass.
func permanent(err error, batch []*mastv1.EventInput) bool {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return true
	case codes.Internal:
		_, err := proto.Marshal(&mastv1.IngestEventsRequest{Events: batch})
		return err != nil
	default:
		return false
	}
}

// next returns the oldest events, as many as go in a batch and at most limit.
func (r *Reporter) next(limit int) []*mastv1.EventInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	var batch []*mastv1.EventInput
	size := 0
	for _, q := range r.buf[:min(len(r.buf), limit)] {
		if size += q.size; size > maxBatchBytes {
			break
		}
		batch = append(batch, q.event)
	}
	return batch
}

// sent takes the n oldest events out of the buffer.
func (r *Reporter) sent(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.buf[:n] {
		r.bytes -= q.size
	}
	r.buf = slices.Delete(r.buf, 0, n)
}

func (r *Reporter) send(ctx context.Context, batch []*mastv1.EventInput) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	res, err := r.client.Events.IngestEvents(ctx, &mastv1.IngestEventsRequest{
		AppId:  r.cfg.AppID,
		Events: batch,
		SentAt: timestamppb.New(time.Now().UTC()),
	})
	if err == nil && res.GetRejected() > 0 {
		r.cfg.Logger.WarnContext(ctx, "mast rejected events", slog.Int("events", int(res.GetRejected())), slog.Any("errors", res.GetErrors()))
	}
	return err
}

// Run sends events periodically, and what remains when ctx ends. Fits
// srv.Worker.
func (r *Reporter) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.cfg.FlushInterval)
	defer ticker.Stop()
	var failing bool
	var lost uint64
	for {
		select {
		case <-ctx.Done():
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := r.Flush(ctx); err != nil {
				r.mu.Lock()
				left := len(r.buf)
				r.mu.Unlock()
				r.cfg.Logger.ErrorContext(ctx, "mast events not sent before the end", slog.Int("events", left), slog.Any("error", err))
			}
			return nil
		case <-r.flushCh:
			// While mast is away the buffer is full of batches: leave it
			// to the ticker.
			if failing {
				continue
			}
		case <-ticker.C:
		}
		err := r.Flush(ctx)
		if failing = err != nil; failing && ctx.Err() == nil {
			r.cfg.Logger.WarnContext(ctx, "mast event flush failed; trying again", slog.Any("error", err))
		}
		if n := r.Dropped(); n != lost {
			r.cfg.Logger.ErrorContext(ctx, "mast events dropped", slog.Uint64("events", n-lost))
			lost = n
		}
	}
}

type exposure struct{ flag, variant, subject string }

// exposures remembers those reported in the last interval, in two halves:
// the older one is forgotten as a whole, after half an interval or when the
// newer one is full.
type exposures struct {
	interval time.Duration
	mu       sync.Mutex
	since    time.Time // when recent was begun
	recent   map[exposure]struct{}
	older    map[exposure]struct{}
}

// add reports whether e was not there.
func (x *exposures) add(e exposure, now time.Time) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if age := now.Sub(x.since); age >= x.interval/2 || len(x.recent) >= maxExposures/2 {
		x.older = x.recent
		if age >= x.interval {
			x.older = nil
		}
		x.recent, x.since = map[exposure]struct{}{}, now
	}
	if _, ok := x.recent[e]; ok {
		return false
	}
	if _, ok := x.older[e]; ok {
		return false
	}
	x.recent[e] = struct{}{}
	return true
}

func (x *exposures) forget(e exposure) {
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.recent, e)
}
