package experiments

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestExperimentLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	exp := Experiment{
		ID:             "exp-1",
		AppID:          "app1",
		Env:            "prod",
		Name:           "Checkout v2",
		FlagKey:        "checkout-layout",
		ControlVariant: "control",
		ExpectedWeights: []VariantWeight{
			{Variant: "control", Weight: 50},
			{Variant: "treatment", Weight: 50},
		},
		PrimaryMetric: MetricDefinition{
			Name:      "payment_conversion",
			EventName: "till.payment.succeeded",
			Kind:      MetricConversion,
		},
		State: StateDraft,
	}
	if err := exp.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := exp.Start(now); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := exp.Pause(now.Add(time.Hour)); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := exp.Conclude("treatment", "winner", now.Add(2*time.Hour)); err != nil {
		t.Fatalf("Conclude: %v", err)
	}
	if err := exp.Start(now.Add(3 * time.Hour)); err == nil {
		t.Fatalf("expected conflict restarting concluded experiment")
	}
}

func TestEvaluateConversionAndAttributionWindow(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	exp := Experiment{
		ID:             "exp-conv",
		AppID:          "app1",
		Env:            "prod",
		Name:           "Conversion test",
		FlagKey:        "checkout-layout",
		ControlVariant: "control",
		ExpectedWeights: []VariantWeight{
			{Variant: "control", Weight: 50},
			{Variant: "treatment", Weight: 50},
		},
		PrimaryMetric: MetricDefinition{
			Name:          "paid",
			EventName:     "payment.succeeded",
			Kind:          MetricConversion,
			WindowSeconds: 3600,
		},
		GuardrailMetrics: []MetricDefinition{
			{
				Name:      "revenue",
				EventName: "payment.succeeded",
				Kind:      MetricMean,
				Guardrail: true,
			},
		},
		State:     StateRunning,
		StartedAt: start,
	}

	var exposures []Exposure
	var outcomes []OutcomeEvent
	// 500 control (10% conversion -> 50 conversions), 500 treatment (18% conversion -> 90 conversions).
	for i := range 500 {
		subj := fmt.Sprintf("c-%d", i)
		exposures = append(exposures, Exposure{SubjectID: subj, Variant: "control", ExposedAt: start.Add(time.Minute)})
		if i < 50 {
			outcomes = append(outcomes, OutcomeEvent{SubjectID: subj, EventName: "payment.succeeded", Value: 10.0, HasValue: true, OccurredAt: start.Add(10 * time.Minute)})
		}
	}
	// Add a pre-exposure and post-window event for c-499 that MUST be ignored.
	outcomes = append(outcomes,
		OutcomeEvent{SubjectID: "c-499", EventName: "payment.succeeded", Value: 99, HasValue: true, OccurredAt: start.Add(30 * time.Second)},
		OutcomeEvent{SubjectID: "c-499", EventName: "payment.succeeded", Value: 99, HasValue: true, OccurredAt: start.Add(3 * time.Hour)},
	)
	for i := range 500 {
		subj := fmt.Sprintf("t-%d", i)
		exposures = append(exposures, Exposure{SubjectID: subj, Variant: "treatment", ExposedAt: start.Add(time.Minute)})
		if i < 90 {
			outcomes = append(outcomes, OutcomeEvent{SubjectID: subj, EventName: "payment.succeeded", Value: 20.0, HasValue: true, OccurredAt: start.Add(15 * time.Minute)})
		}
	}

	res := Evaluate(exp, exposures, outcomes, start.Add(4*time.Hour))
	if res.SRM.Mismatch {
		t.Fatalf("unexpected SRM mismatch for 500/500 split: %+v", res.SRM)
	}
	if len(res.Primary.Variants) != 2 {
		t.Fatalf("expected 2 variants, got %d", len(res.Primary.Variants))
	}
	ctrl := res.Primary.Variants[0]
	treat := res.Primary.Variants[1]
	if ctrl.Conversions != 50 || treat.Conversions != 90 {
		t.Fatalf("unexpected conversions: ctrl=%d treat=%d", ctrl.Conversions, treat.Conversions)
	}
	if !treat.Significant || treat.PValue >= 0.001 {
		t.Fatalf("expected highly significant conversion lift, got p=%v sig=%v", treat.PValue, treat.Significant)
	}
	if math.Abs(treat.Lift-0.08) > 1e-9 {
		t.Fatalf("expected lift 0.08, got %v", treat.Lift)
	}

	// Guardrail continuous revenue mean: ctrl mean = 1.0, treat mean = 3.6.
	revTreat := res.Guardrails[0].Variants[1]
	if !revTreat.Significant || math.Abs(revTreat.Mean-3.6) > 1e-6 {
		t.Fatalf("unexpected revenue guardrail stats: %+v", revTreat)
	}
}

func TestSRMDetection(t *testing.T) {
	weights := []VariantWeight{
		{Variant: "control", Weight: 50},
		{Variant: "treatment", Weight: 50},
	}
	balanced := CheckSRM(map[string]int64{"control": 505, "treatment": 495}, weights)
	if balanced.Mismatch || balanced.PValue < 0.5 {
		t.Fatalf("balanced split should not trigger SRM: %+v", balanced)
	}
	skewed := CheckSRM(map[string]int64{"control": 600, "treatment": 400}, weights)
	if !skewed.Mismatch || skewed.PValue >= 0.001 {
		t.Fatalf("600/400 split must trigger SRM: %+v", skewed)
	}
}

// Whatever values events may have, the results are numbers and can be stored.
func TestExtremeValuesHaveResults(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	exp := Experiment{
		ID: "exp", ControlVariant: "control", StartedAt: start, EndedAt: start.Add(time.Hour),
		ExpectedWeights: []VariantWeight{{Variant: "control", Weight: 50}, {Variant: "treatment", Weight: 50}},
		PrimaryMetric:   MetricDefinition{Name: "revenue", EventName: "paid", Kind: MetricMean},
	}
	const most, least = 1e15, math.SmallestNonzeroFloat64
	for _, values := range [][4]float64{{most, -most, most, -most}, {least, least, most, 1}, {least, 0, 0, least}, {most, most, least, least}} {
		var exposures []Exposure
		var outcomes []OutcomeEvent
		for i, v := range values {
			who := fmt.Sprint(i)
			exposures = append(exposures, Exposure{SubjectID: who, Variant: []string{"control", "treatment"}[i/2], ExposedAt: start})
			for range 3 {
				outcomes = append(outcomes, OutcomeEvent{SubjectID: who, EventName: "paid", Value: v, HasValue: true, OccurredAt: start.Add(time.Minute)})
			}
		}
		if _, err := json.Marshal(Evaluate(exp, exposures, outcomes, start)); err != nil {
			t.Errorf("results of %v: %v", values, err)
		}
	}
}
