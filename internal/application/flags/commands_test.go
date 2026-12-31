package flags_test

import (
	"context"
	"slices"
	"testing"

	appflags "github.com/luminyra/mast/internal/application/flags"
	domain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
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

	svc := appflags.New(memory.NewFlags(), nil, nil, nil)
	svc.Layers = []writ.Layer{record}
	actor := appflags.Actor{Kind: "user", ID: "ada"}
	doc := `{"flags":{"pay":{"default":"on"}}}`

	// Writes invoke writ.Command layers.
	draft, err := svc.PutDraft(ctx, "shop", "prod", doc, 0, 0, actor)
	if err != nil {
		t.Fatalf("PutDraft: %v", err)
	}
	if _, err := svc.DiscardDraft(ctx, "shop", "prod", draft.Revision, actor); err != nil {
		t.Fatalf("DiscardDraft: %v", err)
	}
	rel, err := svc.PublishRelease(ctx, "shop", "prod", appflags.Publication{DocumentJSON: doc, BaseVersion: 0}, actor)
	if err != nil {
		t.Fatalf("PublishRelease: %v", err)
	}
	if _, err := svc.KillFlag(ctx, "shop", "prod", "pay", true, "halt", actor); err != nil {
		t.Fatalf("KillFlag: %v", err)
	}
	if _, err := svc.RollbackRelease(ctx, "shop", "prod", rel.Version, 0, 0, "revert", actor); err != nil {
		t.Fatalf("RollbackRelease: %v", err)
	}
	if _, err := svc.ReportInstance(ctx, domain.InstanceStatus{AppID: "shop", Env: "prod", InstanceID: "pod-1"}); err != nil {
		t.Fatalf("ReportInstance: %v", err)
	}
	if err := svc.ExpireInstances(ctx); err != nil {
		t.Fatalf("ExpireInstances: %v", err)
	}

	want := []string{
		"flags.PutDraft",
		"flags.DiscardDraft",
		"flags.PublishRelease",
		"flags.KillFlag",
		"flags.RollbackRelease",
		"flags.ReportInstance",
		"flags.ExpireInstances",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("commands = %v, want %v", seen, want)
	}

	// Pure read queries must NOT pass through writ command layers.
	seen = nil
	if _, err := svc.GetDraft(ctx, "shop", "prod"); err != nil {
		t.Fatalf("GetDraft: %v", err)
	}
	if _, _, err := svc.DiffDraft(ctx, "shop", "prod"); err != nil {
		t.Fatalf("DiffDraft: %v", err)
	}
	if _, err := svc.GetRelease(ctx, "shop", "prod", 0); err != nil {
		t.Fatalf("GetRelease: %v", err)
	}
	if _, _, err := svc.ListReleases(ctx, "shop", "prod", "", 10); err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if _, err := svc.ListAudit(ctx, "shop", wake.Query{}); err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if _, err := svc.ListInstances(ctx, "shop", "prod"); err != nil {
		t.Fatalf("ListInstances: %v", err)
	}
	if _, err := svc.Evaluate(ctx, "shop", "prod", "pay", vane.Context{Subject: "u1"}, false, ""); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if _, err := svc.Snapshot(ctx, "shop", "prod", vane.Context{Subject: "u1"}); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("read queries invoked command layers: %v", seen)
	}
}
