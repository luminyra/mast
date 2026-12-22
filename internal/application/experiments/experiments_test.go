package experiments

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	domain "github.com/luminyra/mast/internal/domain/experiments"
)

type memExpStore struct {
	mu      sync.Mutex
	exps    map[string]domain.Experiment
	results map[string]domain.Results
}

func newMemExpStore() *memExpStore {
	return &memExpStore{
		exps:    map[string]domain.Experiment{},
		results: map[string]domain.Results{},
	}
}

func (m *memExpStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *memExpStore) CreateExperiment(_ context.Context, exp domain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}

func (m *memExpStore) GetExperiment(_ context.Context, appID, env, id string) (domain.Experiment, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exps[appID+":"+env+":"+id]
	return e, ok, nil
}

func (m *memExpStore) ListExperiments(_ context.Context, appID, env string) ([]domain.Experiment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Experiment
	for _, e := range m.exps {
		if e.AppID == appID && e.Env == env {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *memExpStore) UpdateExperiment(_ context.Context, exp domain.Experiment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exps[exp.AppID+":"+exp.Env+":"+exp.ID] = exp
	return nil
}

func (m *memExpStore) SaveResults(_ context.Context, appID, env string, res domain.Results) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results[appID+":"+env+":"+res.ExperimentID] = res
	return nil
}

func (m *memExpStore) GetResults(_ context.Context, appID, env, id string) (domain.Results, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.results[appID+":"+env+":"+id]
	return r, ok, nil
}

type staticReader struct {
	exposures []domain.Exposure
	outcomes  []domain.OutcomeEvent
}

func (r staticReader) ListExposures(_ context.Context, _, _, _ string, _, _ time.Time) ([]domain.Exposure, error) {
	return r.exposures, nil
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

	svc := New(newMemExpStore(), staticReader{exposures: exposures, outcomes: outcomes}, nil, nil, nil)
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
	}, Actor{Kind: "user", ID: "ada"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Start(ctx, "app1", "prod", created.ID, Actor{Kind: "user", ID: "ada"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	res, err := svc.GetResults(ctx, "app1", "prod", created.ID)
	if err != nil {
		t.Fatalf("GetResults: %v", err)
	}
	if res.SRM.Mismatch || !res.Primary.Variants[1].Significant {
		t.Fatalf("unexpected results: srm=%+v primary=%+v", res.SRM, res.Primary.Variants[1])
	}

	concluded, err := svc.Conclude(ctx, "app1", "prod", created.ID, "treatment", "shipped", Actor{Kind: "user", ID: "ada"})
	if err != nil || concluded.State != domain.StateConcluded {
		t.Fatalf("Conclude = (%+v, %v)", concluded, err)
	}
}
