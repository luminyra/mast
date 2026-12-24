package events

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// ExposureEventName is the reserved event name for vane flag exposures.
const ExposureEventName = "$mast.exposure"

// DefaultEnv is the environment of an event that names none.
const DefaultEnv = "prod"

// Platforms are the services of the platform whose events mast takes. Such an
// event has the ID <service>:<its ID there> and the source
// platform:<service>, which no app can report.
var Platforms = []string{"lark", "till", "ward"}

// PlatformSource starts the source of the platform's events.
const PlatformSource = "platform:"

// MaxClockFutureSkew clamps client timestamps that are unreasonably far ahead.
const MaxClockFutureSkew = 5 * time.Minute

// MaxClockPastAge clamps client timestamps older than 30 days.
const MaxClockPastAge = 30 * 24 * time.Hour

// Event is an incoming event ready to be validated, redacted, and persisted.
type Event struct {
	EventID     string
	AppID       string
	Env         string
	Name        string
	SubjectID   string
	AnonymousID string
	OrgID       string
	Source      string
	Value       *float64
	Properties  map[string]any
	OccurredAt  time.Time
	ReceivedAt  time.Time
}

// Validate checks envelope invariants of an Event: whatever would make the
// database refuse it, and with it the rest of its batch, is caught here.
func (e Event) Validate() error {
	if err := veto.All(
		veto.Field("event_id", e.EventID, veto.MaxRunes(256)),
		veto.Field("app_id", e.AppID, veto.Required, veto.MaxRunes(128)),
		veto.Field("env", e.Env, veto.Required, veto.MaxRunes(64)),
		veto.Field("name", e.Name, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if strings.TrimSpace(e.SubjectID) == "" && strings.TrimSpace(e.AnonymousID) == "" {
		return fault.Invalid("either subject_id or anonymous_id is required", nil)
	}
	if strings.ContainsRune(e.EventID+e.Env+e.Name+e.SubjectID+e.AnonymousID+e.OrgID+e.Source, 0) {
		return fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	if e.Value != nil && (math.IsNaN(*e.Value) || math.IsInf(*e.Value, 0)) {
		return fault.Invalid("value must be a finite number", nil)
	}
	// The flag of an exposure is in an index, which holds no long values.
	if flag, ok := e.Properties["flag"]; ok && e.Name == ExposureEventName {
		if s, ok := flag.(string); !ok || len(s) > 512 {
			return fault.Invalid("properties.flag must be a string of at most 512 bytes", nil)
		}
	}
	return nil
}

// ValidateReported is Validate for an event that an app reports. One with the
// ID of a platform event would have mast drop that as sent twice, and one that
// only looks like it would mislead whoever reads the events.
func (e Event) ValidateReported() error {
	id, source := visible(e.EventID), visible(e.Source)
	for _, service := range Platforms {
		if strings.HasPrefix(id, service+":") {
			return fault.Invalid(fmt.Sprintf("event_id must not start with %q, which is reserved for events of the platform", service+":"), nil)
		}
	}
	if strings.HasPrefix(source, PlatformSource) {
		return fault.Invalid(fmt.Sprintf("source must not start with %q, which is reserved for events of the platform", PlatformSource), nil)
	}
	return e.Validate()
}

// visible is s in lowercase without what cannot be seen: the space around it,
// and control and zero-width characters anywhere.
func visible(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
			return -1
		}
		return r
	}, s)))
}

// NormalizeTimestamp applies clock-skew adjustment when clientSentAt is set
// and clamps timestamps to a sane window around receivedAt.
func NormalizeTimestamp(occurredAt, clientSentAt, receivedAt time.Time) time.Time {
	if receivedAt.IsZero() {
		receivedAt = time.Now().UTC()
	}
	if occurredAt.IsZero() {
		return receivedAt.UTC()
	}
	ts := occurredAt.UTC()
	if !clientSentAt.IsZero() {
		skew := receivedAt.UTC().Sub(clientSentAt.UTC())
		ts = ts.Add(skew)
	}
	if ts.After(receivedAt.Add(MaxClockFutureSkew)) {
		return receivedAt.UTC()
	}
	if ts.Before(receivedAt.Add(-MaxClockPastAge)) {
		return receivedAt.Add(-MaxClockPastAge).UTC()
	}
	return ts
}

// IngestError records a rejected event for schema governance visibility.
type IngestError struct {
	ID          string
	AppID       string
	EventID     string
	EventName   string
	Reason      string
	PayloadJSON string
	OccurredAt  time.Time
}

// Alias links a pre-login anonymous_id to an authenticated ward subject_id.
type Alias struct {
	AppID       string
	AnonymousID string
	SubjectID   string
	CreatedAt   time.Time
}

// Granularity controls rollup time bucketing.
type Granularity string

const (
	GranularityHour Granularity = "hour"
	GranularityDay  Granularity = "day"
)

// ParseGranularity validates and parses a rollup granularity string.
func ParseGranularity(s string) (Granularity, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "hour":
		return GranularityHour, nil
	case "day":
		return GranularityDay, nil
	default:
		return "", fault.Invalid(fmt.Sprintf("unsupported granularity %q (want hour or day)", s), nil)
	}
}

// MetricPoint is one bucket of a pre-aggregated metric series.
type MetricPoint struct {
	Bucket         time.Time
	Count          int64
	UniqueSubjects int64
	ValueSum       float64
}
