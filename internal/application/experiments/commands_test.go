package experiments_test

import (
	"context"
	"slices"
	"testing"

	appexp "github.com/luminyra/mast/internal/application/experiments"
	domain "github.com/luminyra/mast/internal/domain/experiments"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/writ"
)

func TestWriteCommandsInvokeLayersAndReadsStayOutsideWrit(t *testing.T) {
	ctx := context.Background()
	var seen []string
	record := writ.Middleware(func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		if call.Kind != writ.CommandKind {
			t.Errorf("unexpected kind %q for %q", call.Kind, call.Operation)
		}
		seen = append(seen, call.Operation)
		return next(ctx)
	})

	svc := appexp.New(memory.NewExperiments(), staticReader{}, nil, nil, memory.IDs("exp"))
	svc.Layers = []writ.Layer{record}
	actor := appexp.Actor{Kind: "user", ID: "ada"}

	exp, err := svc.Create(ctx, domain.Experiment{
		AppID:          "app1",
		Env:            "prod",
		Name:           "Test",
		FlagKey:        "flag-1",
		ControlVariant: "control",
		ExpectedWeights: []domain.VariantWeight{
			{Variant: "control", Weight: 50},
			{Variant: "treatment", Weight: 50},
		},
		PrimaryMetric: domain.MetricDefinition{
			Name:      "conv",
			EventName: "order.paid",
			Kind:      domain.MetricConversion,
		},
	}, actor)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.Start(ctx, "app1", "prod", exp.ID, actor); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(ctx, "app1", "prod", exp.ID, actor); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := svc.Conclude(ctx, "app1", "prod", exp.ID, "treatment", "done", actor); err != nil {
		t.Fatalf("Conclude: %v", err)
	}

	want := []string{
		"experiments.Create",
		"experiments.Start",
		"experiments.Pause",
		"experiments.Conclude",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("commands = %v, want %v", seen, want)
	}

	// Pure read queries must NOT pass through writ command layers.
	seen = nil
	if _, err := svc.Get(ctx, "app1", "prod", exp.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if _, err := svc.List(ctx, "app1", "prod"); err != nil {
		t.Fatalf("List: %v", err)
	}
	if _, err := svc.GetResults(ctx, "app1", "prod", exp.ID); err != nil {
		t.Fatalf("GetResults: %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("read queries invoked command layers: %v", seen)
	}
}
