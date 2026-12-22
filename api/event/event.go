// Package event defines the events that mast publishes to NATS JetStream and
// posts to apps' webhook endpoints: flag release publications, kill switches,
// experiment conclusions, and cleaned custom events.
//
// It imports only the standard library so any service can decode mast events.
package event

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Type names what a mast event tells of.
type Type string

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
	return orDefault(prefix) + "." + app + "." + string(t)
}

// Subjects returns the NATS subject filter for all events of app (or all apps if empty).
func Subjects(prefix, app string) string {
	if app == "" {
		return orDefault(prefix) + ".>"
	}
	return orDefault(prefix) + "." + app + ".>"
}

func orDefault(prefix string) string {
	if prefix == "" {
		return DefaultSubjectPrefix
	}
	return prefix
}

// Matches reports whether t matches pattern (exact, prefix "*", or "*").
func (t Type) Matches(pattern string) bool {
	if pattern == "*" || pattern == string(t) {
		return true
	}
	if p, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(string(t), p)
	}
	return false
}

// Headers carried on NATS messages in addition to dove's envelope.
const (
	HeaderType = "Mast-Event-Type"
	HeaderApp  = "Mast-App-Id"
	HeaderEnv  = "Mast-Env"
)

// Message is the JSON envelope of every mast event.
type Message[D any] struct {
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

// TypeOf extracts the event Type from raw JSON without decoding Data.
func TypeOf(body []byte) (Type, error) {
	var env struct {
		Type Type `json:"type"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return "", fmt.Errorf("mast event: %w", err)
	}
	if env.Type == "" {
		return "", errors.New("mast event: missing type")
	}
	return env.Type, nil
}

// Decode decodes a raw JSON body into Message[D], stamping id.
func Decode[D any](id string, body []byte) (Message[D], error) {
	var m Message[D]
	if err := json.Unmarshal(body, &m); err != nil {
		return m, fmt.Errorf("mast event: %w", err)
	}
	m.ID = id
	return m, nil
}
