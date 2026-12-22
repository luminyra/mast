package experiments

import (
	"fmt"
	"time"

	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/veto"
)

// State tracks the lifecycle of an experiment.
type State string

const (
	StateDraft     State = "draft"
	StateRunning   State = "running"
	StatePaused    State = "paused"
	StateConcluded State = "concluded"
)

// MetricKind determines whether a metric is a binary conversion rate or continuous mean.
type MetricKind string

const (
	MetricConversion MetricKind = "conversion"
	MetricMean       MetricKind = "mean"
)

// MetricDefinition binds an event name to an experiment metric.
type MetricDefinition struct {
	Name          string     `json:"name"`
	EventName     string     `json:"eventName"`
	Kind          MetricKind `json:"kind"`
	Guardrail     bool       `json:"guardrail,omitempty"`
	WindowSeconds int64      `json:"windowSeconds,omitempty"`
}

// Validate verifies a MetricDefinition.
func (m MetricDefinition) Validate() error {
	if err := veto.All(
		veto.Field("name", m.Name, veto.Required, veto.MaxRunes(128)),
		veto.Field("event_name", m.EventName, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if m.Kind != MetricConversion && m.Kind != MetricMean {
		return fault.Invalid(fmt.Sprintf("invalid metric kind %q", m.Kind), nil)
	}
	if m.WindowSeconds < 0 {
		return fault.Invalid("window_seconds must be >= 0", nil)
	}
	return nil
}

// VariantWeight declares the expected traffic split for SRM validation.
type VariantWeight struct {
	Variant string  `json:"variant"`
	Weight  float64 `json:"weight"`
}

// Experiment binds a vane split flag to primary and guardrail metrics.
type Experiment struct {
	ID               string
	AppID            string
	Env              string
	Name             string
	Hypothesis       string
	FlagKey          string
	ControlVariant   string
	ExpectedWeights  []VariantWeight
	PrimaryMetric    MetricDefinition
	GuardrailMetrics []MetricDefinition
	State            State
	WinningVariant   string
	Conclusion       string
	StartedAt        time.Time
	EndedAt          time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Validate checks invariants of an Experiment definition.
func (e Experiment) Validate() error {
	if err := veto.All(
		veto.Field("app_id", e.AppID, veto.Required, veto.MaxRunes(128)),
		veto.Field("env", e.Env, veto.Required, veto.MaxRunes(64)),
		veto.Field("name", e.Name, veto.Required, veto.MaxRunes(128)),
		veto.Field("flag_key", e.FlagKey, veto.Required, veto.MaxRunes(128)),
		veto.Field("control_variant", e.ControlVariant, veto.Required, veto.MaxRunes(128)),
	); err != nil {
		return fault.Invalid(err.Error(), err)
	}
	if len(e.ExpectedWeights) < 2 {
		return fault.Invalid("expected_weights must include at least 2 variants", nil)
	}
	hasControl := false
	seen := make(map[string]struct{}, len(e.ExpectedWeights))
	for _, vw := range e.ExpectedWeights {
		if vw.Variant == "" || vw.Weight <= 0 {
			return fault.Invalid("each variant weight must have a non-empty variant and weight > 0", nil)
		}
		if _, dup := seen[vw.Variant]; dup {
			return fault.Invalid(fmt.Sprintf("duplicate variant %q in expected_weights", vw.Variant), nil)
		}
		seen[vw.Variant] = struct{}{}
		if vw.Variant == e.ControlVariant {
			hasControl = true
		}
	}
	if !hasControl {
		return fault.Invalid(fmt.Sprintf("control_variant %q must be present in expected_weights", e.ControlVariant), nil)
	}
	if err := e.PrimaryMetric.Validate(); err != nil {
		return fault.Invalid(fmt.Sprintf("primary_metric: %v", err), err)
	}
	for i, gm := range e.GuardrailMetrics {
		if err := gm.Validate(); err != nil {
			return fault.Invalid(fmt.Sprintf("guardrail_metrics[%d]: %v", i, err), err)
		}
	}
	return nil
}

// Start transitions a draft or paused experiment to running.
func (e *Experiment) Start(now time.Time) error {
	if e.State != StateDraft && e.State != StatePaused {
		return fault.Conflict(fmt.Sprintf("cannot start experiment in state %q", e.State))
	}
	if e.StartedAt.IsZero() {
		e.StartedAt = now.UTC()
	}
	e.State = StateRunning
	e.UpdatedAt = now.UTC()
	return nil
}

// Pause transitions a running experiment to paused.
func (e *Experiment) Pause(now time.Time) error {
	if e.State != StateRunning {
		return fault.Conflict(fmt.Sprintf("cannot pause experiment in state %q", e.State))
	}
	e.State = StatePaused
	e.UpdatedAt = now.UTC()
	return nil
}

// Conclude finishes a running or paused experiment with an optional winner.
func (e *Experiment) Conclude(winningVariant, conclusion string, now time.Time) error {
	if e.State != StateRunning && e.State != StatePaused {
		return fault.Conflict(fmt.Sprintf("cannot conclude experiment in state %q", e.State))
	}
	if winningVariant != "" {
		found := false
		for _, vw := range e.ExpectedWeights {
			if vw.Variant == winningVariant {
				found = true
				break
			}
		}
		if !found {
			return fault.Invalid(fmt.Sprintf("winning_variant %q is not part of this experiment", winningVariant), nil)
		}
	}
	e.State = StateConcluded
	e.WinningVariant = winningVariant
	e.Conclusion = conclusion
	e.EndedAt = now.UTC()
	e.UpdatedAt = now.UTC()
	return nil
}
