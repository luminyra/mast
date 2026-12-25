package experiments_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	appexp "github.com/luminyra/mast/internal/application/experiments"
	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/testkit/memory"
)

type staticReader struct {
	exposures []domain.Exposure
	outcomes  []domain.OutcomeEvent
}

func (r staticReader) ListExposures(_ context.Context, _, _, _ string, _, _ time.Time) ([]domain.Exposure, error) {
	return r.exposures, nil
}

func (staticReader) Snapshot(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (r staticReader) ListOutcomes(_ context.Context, _, _ string, _ []string, _, _ time.Time) ([]domain.OutcomeEvent, error) {
	return r.outcomes, nil
}

func TestExperimentServiceFlow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)

	var exposures []domain.Exposure
	var outcomes []domain.OutcomeEvent
	for i := range 200 {
		exposures = append(exposures, domain.Exposure{SubjectID: fmt.Sprintf("c%d", i), Variant: "control", ExposedAt: now.Add(time.Minute)})
		if i < 20 {
			outcomes = append(outcomes, domain.OutcomeEvent{SubjectID: fmt.Sprintf("c%d", i), EventName: "till.payment.succeeded", Value: 1, HasValue: true, OccurredAt: now.Add(5 * time.Minute)})
		}
		exposures = append(exposures, domain.Exposure{SubjectID: fmt.Sprintf("t%d", i), Variant: "treatment", ExposedAt: now.Add(time.Minute)})
		if i < 45 {
			outcomes = append(outcomes, domain.OutcomeEvent{SubjectID: fmt.Sprintf("t%d", i), EventName: "till.payment.succeeded", Value: 1, HasValue: true, OccurredAt: now.Add(5 * time.Minute)})
		}
	}

	svc := appexp.New(memory.NewExperiments(), staticReader{exposures: exposures, outcomes: outcomes}, nil, nil, memory.IDs("exp"))
	svc.SetClock(func() time.Time { return now })

	created, err := svc.Create(ctx, domain.Experiment{
		AppID:          "app1",
		Env:            "prod",
		Name:           "Pricing Page Test",
		FlagKey:        "pricing-v2",
		ControlVariant: "control",
		ExpectedWeights: []domain.VariantWeight{
			{Variant: "control", Weight: 50},
			{Variant: "treatment", Weight: 50},
		},
		PrimaryMetric: domain.MetricDefinition{
			Name:      "paid_conversion",
			EventName: "till.payment.succeeded",
			Kind:      domain.MetricConversion,
		},
	}, appexp.Actor{Kind: "user", ID: "ada"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Start(ctx, "app1", "prod", created.ID, appexp.Actor{Kind: "user", ID: "ada"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	res, err := svc.GetResults(ctx, "app1", "prod", created.ID)
	if err != nil {
		t.Fatalf("GetResults: %v", err)
	}
	if res.SRM.Mismatch || !res.Primary.Variants[1].Significant {
		t.Fatalf("unexpected results: srm=%+v primary=%+v", res.SRM, res.Primary.Variants[1])
	}

	concluded, err := svc.Conclude(ctx, "app1", "prod", created.ID, "treatment", "shipped", appexp.Actor{Kind: "user", ID: "ada"})
	if err != nil || concluded.State != domain.StateConcluded {
		t.Fatalf("Conclude = (%+v, %v)", concluded, err)
	}
}
