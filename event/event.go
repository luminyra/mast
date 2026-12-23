// Package event defines the events that mast publishes to NATS JetStream and
// posts to apps' webhook endpoints: flag release publications, kill switches,
// experiment conclusions, and cleaned custom events.
//
// It is a module of its own that imports the standard library and dove's event
// envelope alone, so that any service can decode mast's events without mast's
// gRPC contract. The sdk module receives them.
package event

import (
	"cmp"
	"fmt"
	"time"

	"github.com/luminyra/dove/envelope"
)

// Type names what a mast event tells of. mast may add types, which a receiver
// acknowledges and ignores. Its Matches and MatchesAny compare it with
// patterns such as "flag.*".
type Type = envelope.Type

const (
	ReleasePublished    Type = "flag.release.published"
	FlagKilled          Type = "flag.killed"
	ExperimentConcluded Type = "experiment.concluded"
	EventIngested       Type = "event.ingested"
)

// Types lists every event type mast publishes.
var Types = []Type{ReleasePublished, FlagKilled, ExperimentConcluded, EventIngested}

// DefaultSubjectPrefix precedes app and type in NATS subjects when
// events.subject_prefix is unset.
const DefaultSubjectPrefix = "mast.events"

// Subject returns the NATS subject for an event of app and type.
func Subject(prefix, app string, t Type) string {
	return envelope.Subject(cmp.Or(prefix, DefaultSubjectPrefix), app, t)
}

// Subjects returns the NATS subject filter for all events of app (or all apps if empty).
func Subjects(prefix, app string) string {
	return envelope.Subjects(cmp.Or(prefix, DefaultSubjectPrefix), app)
}

// Headers carried on NATS messages in addition to dove's envelope.
const (
	HeaderType = "Mast-Event-Type"
	HeaderApp  = "Mast-App-Id"
	HeaderEnv  = "Mast-Env"
)

// Message is the JSON envelope of every mast event.
type Message[D any] struct {
	// ID identifies the event: the webhook-id header of a webhook and the
	// message ID on NATS. It is the same in every delivery, so use it to drop
	// one already handled. It is not part of the body.
	ID        string    `json:"-"`
	Type      Type      `json:"type"`
	AppID     string    `json:"appId"`
	Timestamp time.Time `json:"timestamp"`
	Data      D         `json:"data"`
}

// ReleasePublishedData describes a newly published flag release.
type ReleasePublishedData struct {
	AppID       string `json:"appId"`
	Env         string `json:"env"`
	Version     int64  `json:"version"`
	SHA256      string `json:"sha256"`
	Comment     string `json:"comment,omitempty"`
	PublishedBy string `json:"publishedBy,omitempty"`
	// KilledFlags are the flags whose kill switch is on in the release,
	// sorted. A rollback or a new document leaves on those that were.
	KilledFlags []string `json:"killedFlags,omitempty"`
}

// FlagKilledData describes an emergency kill-switch toggle.
type FlagKilledData struct {
	AppID   string `json:"appId"`
	Env     string `json:"env"`
	FlagKey string `json:"flagKey"`
	Killed  bool   `json:"killed"`
	Version int64  `json:"version"`
	Actor   string `json:"actor,omitempty"`
}

// ExperimentConcludedData describes a concluded A/B experiment.
type ExperimentConcludedData struct {
	AppID          string `json:"appId"`
	Env            string `json:"env"`
	ExperimentID   string `json:"experimentId"`
	FlagKey        string `json:"flagKey"`
	WinningVariant string `json:"winningVariant,omitempty"`
	Conclusion     string `json:"conclusion,omitempty"`
}

// EventIngestedData carries a validated, redacted event forwarded downstream.
type EventIngestedData struct {
	EventID     string         `json:"eventId"`
	AppID       string         `json:"appId"`
	Env         string         `json:"env"`
	Name        string         `json:"name"`
	SubjectID   string         `json:"subjectId,omitempty"`
	AnonymousID string         `json:"anonymousId,omitempty"`
	OrgID       string         `json:"orgId,omitempty"`
	Source      string         `json:"source,omitempty"`
	Value       *float64       `json:"value,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
	OccurredAt  time.Time      `json:"occurredAt"`
}

// ErrMalformed marks a body that is not an event of mast, or whose data does
// not have the form of its type, which no retry can handle: a consumer should
// drop it.
var ErrMalformed = envelope.ErrMalformed

// TypeOf returns the type of the event in body. Every event of mast has one,
// so a body without is malformed.
func TypeOf(body []byte) (Type, error) {
	t, err := envelope.TypeOf(body)
	if err == nil && t == "" {
		err = fmt.Errorf("%w: missing type", ErrMalformed)
	}
	return t, err
}

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	m, err := envelope.Unmarshal[Message[D]](body)
	m.ID = id
	return m, err
}
