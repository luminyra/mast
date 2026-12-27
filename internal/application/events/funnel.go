package events

import (
	"context"
	"strings"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/domain/flags"
)

// Funnel selects an ordered sequence in one app, environment and reporting
// source. A missing referral property denotes an ordinary visit.
type Funnel struct {
	Env         string    `json:"env"`
	Source      string    `json:"source"`
	Campaign    string    `json:"campaign"`
	Channel     string    `json:"channel"`
	Placement   string    `json:"placement"`
	Link        string    `json:"link"`
	Referral    string    `json:"referral"`
	StartTime   time.Time `json:"startTime"`
	EndTime     time.Time `json:"endTime"`
	Steps       []string  `json:"steps"`
	Attribution string    `json:"attribution"`
}

// FunnelStep counts all matching events, the people they are of and the
// subset of those people who completed the sequence up to this step.
type FunnelStep struct {
	Name    string `json:"name" db:"name"`
	Count   int64  `json:"count" db:"total"`
	Unique  int64  `json:"unique" db:"visitors"`
	Reached int64  `json:"reached" db:"reached"`
}

// FunnelReader counts the entire sequence in one snapshot, without returning
// identifiers or event properties to the caller.
type FunnelReader interface {
	QueryFunnel(ctx context.Context, app string, q Funnel) ([]FunnelStep, error)
}

// Validate bounds the work per request and rejects ambiguous selections.
func (q Funnel) Validate() error {
	if err := flags.ValidateEnv(q.Env); err != nil {
		return err
	}
	if q.StartTime.IsZero() || q.EndTime.IsZero() || !q.StartTime.Before(q.EndTime) || q.EndTime.Sub(q.StartTime) > 93*24*time.Hour {
		return fault.Invalid("use a nonempty time range of at most 93 days", nil)
	}
	if q.Referral != "" && q.Referral != "true" && q.Referral != "false" {
		return fault.Invalid("referral must be true or false", nil)
	}
	if q.Attribution != "" && q.Attribution != "last" && q.Attribution != "first" {
		return fault.Invalid("attribution must be first or last", nil)
	}
	if len(q.Steps) == 0 || len(q.Steps) > 12 {
		return fault.Invalid("use 1 to 12 steps", nil)
	}
	valid := func(label string) bool {
		return label != "" && len(label) <= 128 && label == strings.TrimSpace(label) && !strings.ContainsRune(label, 0)
	}
	if !valid(q.Source) {
		return fault.Invalid("a reporting source is required", nil)
	}
	for _, step := range q.Steps {
		if !valid(step) {
			return fault.Invalid("invalid step name", nil)
		}
	}
	for _, value := range []string{q.Campaign, q.Channel, q.Placement, q.Link} {
		if value != "" && !valid(value) {
			return fault.Invalid("invalid dimension value", nil)
		}
	}
	return nil
}
