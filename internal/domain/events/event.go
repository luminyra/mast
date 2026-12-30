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
var Platforms = []string{"lark", "murmur", "till", "ward"}

// PlatformSource starts the source of the platform's events.
const PlatformSource = "platform:"

// ClientSource is the source of what a browser or an app reports itself, and
// starts it when the client says more: client:web. Such an event is stored
// under client:<who sent it>:<its ID>, so that it never has the ID of a
// backend's or of somebody else's.
const ClientSource = "client"

// AnonymousPrefix starts the subject that stands for somebody known by an
// anonymous ID alone, in flags and in what is counted of people. No user has
// such an ID, so naming a user's as an anonymous one makes nobody that user.
const AnonymousPrefix = "anon:"

// AnonymousSubject is the subject of anonymousID, or empty without one.
func AnonymousSubject(anonymousID string) string {
	if anonymousID == "" {
		return ""
	}
	return AnonymousPrefix + anonymousID
}

// MaxClockFutureSkew clamps client timestamps that are unreasonably far ahead.
const MaxClockFutureSkew = 5 * time.Minute

// MaxClockPastAge clamps client timestamps older than 30 days.
const MaxClockPastAge = 30 * 24 * time.Hour

// MaxIdentity is how many characters whoever an event is of may have in each of
// their IDs, and MaxValue how far from zero a value may be, so that a sum of
// any events, and what experiments make of it, is a number.
const (
	MaxIdentity = 128
	MaxValue    = 1e15
)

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
		veto.Field("subject_id", e.SubjectID, veto.MaxRunes(MaxIdentity)),
		veto.Field("anonymous_id", e.AnonymousID, veto.MaxRunes(MaxIdentity)),
		veto.Field("org_id", e.OrgID, veto.MaxRunes(MaxIdentity)),
		veto.Field("source", e.Source, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if strings.TrimSpace(e.SubjectID) == "" && strings.TrimSpace(e.AnonymousID) == "" {
		return fault.Invalid("either subject_id or anonymous_id is required", nil)
	}
	if strings.ContainsRune(e.EventID+e.Env+e.Name+e.SubjectID+e.AnonymousID+e.OrgID+e.Source, 0) {
		return fault.Invalid("identifiers must not contain NUL characters", nil)
	}
	if e.Value != nil && !(math.Abs(*e.Value) <= MaxValue) { // NaN neither
		return fault.Invalid("value must be a number from -1e15 to 1e15", nil)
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
	if e.Source == "beacon" && (!strings.HasPrefix(e.EventID, "beacon:") || e.AnonymousID != "" && !ManagedVisitor(e.AnonymousID)) {
		return fault.Invalid("beacon events require a beacon: event_id and, if present, a beacon_ anonymous_id", nil)
	}
	id, source := visible(e.EventID), visible(e.Source)
	for _, service := range Platforms {
		if strings.HasPrefix(id, service+":") {
			return fault.Invalid(fmt.Sprintf("event_id must not start with %q, which is reserved for events of the platform", service+":"), nil)
		}
	}
	if strings.HasPrefix(id, ClientSource+":") {
		return fault.Invalid(fmt.Sprintf("event_id must not start with %q, which is reserved for events of browsers and apps", ClientSource+":"), nil)
	}
	if strings.HasPrefix(source, PlatformSource) {
		return fault.Invalid(fmt.Sprintf("source must not start with %q, which is reserved for events of the platform", PlatformSource), nil)
	}
	return e.Validate()
}

// ManagedVisitor marks an anonymous ID whose owner is vouched for by the
// app's backend. A visitor must never be able to claim it directly.
func ManagedVisitor(id string) bool {
	return strings.HasPrefix(id, "beacon_")
}

// Managed reports whether the event uses the reserved backend namespace,
// including the ID which would otherwise block a future delivery.
func (e Event) Managed() bool {
	return e.Source == "beacon" || strings.HasPrefix(e.EventID, "beacon:") ||
		ManagedVisitor(e.AnonymousID) || strings.HasPrefix(e.SubjectID, AnonymousPrefix+"beacon_")
}

// ValidateClient is ValidateReported for an event that a browser or an app
// reports itself. Anybody can send one, so it cannot have the name of a
// platform event either, which counts by its name in series and experiments.
func (e Event) ValidateClient() error {
	if e.Managed() {
		return fault.Invalid("a managed event can only be sent by the backend", nil)
	}
	if err := e.ValidateReported(); err != nil {
		return err
	}
	name := visible(e.Name)
	for _, service := range Platforms {
		if strings.HasPrefix(name, service+".") {
			return fault.Invalid(fmt.Sprintf("name must not start with %q, which only the platform and the app's backend may report", service+"."), nil)
		}
	}
	return nil
}

// FromClient returns e as what a browser or an app reported, with the access
// token of user, or as nobody known when user is empty. Its ID gets a digest
// of the sender, so that nobody takes the ID of another's event first, which
// would then be dropped as sent twice. Sent again by the same, it has the same.
func (e Event) FromClient(user string) Event {
	e.EventID = ClientIDPrefix(user, e.AnonymousID) + e.EventID
	if e.Source == "" || e.Source == ClientSource {
		e.Source = ClientSource
	} else {
		e.Source = ClientSource + ":" + e.Source
	}
	return e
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

// Alias links a pre-login anonymous_id to an authenticated ward subject_id:
// what arrived under it before CreatedAt is the subject's too. Later events
// are theirs when they say so, with the access token or from the backend.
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
