package settings_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/adapter/audit"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/seal/safe"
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

	wakeRec, err := wake.New(wake.NewMemory(), wake.Options{Chain: true})
	if err != nil {
		t.Fatalf("wake.New: %v", err)
	}
	rawKey, err := safe.ParseKey(safe.GenerateKey())
	if err != nil {
		t.Fatalf("ParseKey: %v", err)
	}
	ring, err := safe.NewKeyring(safe.Key{ID: "1", Secret: rawKey})
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}

	changed := 0
	svc := &settings.Service{
		Store:   memory.NewSettings(),
		Secrets: ring,
		Audit:   audit.Wake{R: wakeRec},
		Changed: func(context.Context) { changed++ },
		Layers:  []writ.Layer{record},
	}
	by := appflags.Actor{Kind: "user", ID: "ada"}

	if err := svc.CreateApp(ctx, by, "shop", false); err != nil {
		t.Fatalf("CreateApp: %v", err)
	}
	if err := svc.SwitchApp(ctx, by, "shop", false); err != nil {
		t.Fatalf("SwitchApp: %v", err)
	}
	if err := svc.SetEventsOnly(ctx, by, "shop", true); err != nil {
		t.Fatalf("SetEventsOnly(true): %v", err)
	}
	if err := svc.SetEventsOnly(ctx, by, "shop", false); err != nil {
		t.Fatalf("SetEventsOnly(false): %v", err)
	}
	if err := svc.SetWardKey(ctx, by, "shop", ""); err != nil {
		t.Fatalf("SetWardKey: %v", err)
	}
	k, _, err := svc.CreateKey(ctx, by, "shop", settings.NewKey{Name: "srv", Kind: settings.Publish})
	if err != nil {
		t.Fatalf("CreateKey: %v", err)
	}
	if err := svc.RevokeKey(ctx, by, "shop", k.ID); err != nil {
		t.Fatalf("RevokeKey: %v", err)
	}
	if _, err := svc.SaveWebhook(ctx, by, "shop", settings.NewWebhook{Enabled: true, URL: "https://example.com/hook"}); err != nil {
		t.Fatalf("SaveWebhook: %v", err)
	}
	if _, err := svc.RotateSecret(ctx, by, "shop", time.Hour); err != nil {
		t.Fatalf("RotateSecret: %v", err)
	}
	if err := svc.DeleteWebhook(ctx, by, "shop"); err != nil {
		t.Fatalf("DeleteWebhook: %v", err)
	}
	if err := svc.DeleteApp(ctx, by, "shop"); err != nil {
		t.Fatalf("DeleteApp: %v", err)
	}
	if err := svc.CreateApp(ctx, by, "temp", false); err != nil {
		t.Fatalf("CreateApp(temp): %v", err)
	}
	if err := svc.AppGone(ctx, "temp"); err != nil {
		t.Fatalf("AppGone: %v", err)
	}

	want := []string{
		"settings.CreateApp",
		"settings.SwitchApp",
		"settings.SetEventsOnly",
		"settings.SetEventsOnly",
		"settings.SetWardKey",
		"settings.CreateKey",
		"settings.RevokeKey",
		"settings.SaveWebhook",
		"settings.RotateSecret",
		"settings.DeleteWebhook",
		"settings.DeleteApp",
		"settings.CreateApp",
		"settings.AppGone",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("commands = %v, want %v", seen, want)
	}
	if changed != len(want) {
		t.Fatalf("Changed called %d times, want %d", changed, len(want))
	}

	// Failed validation must not invoke Changed.
	prevChanged := changed
	if err := svc.CreateApp(ctx, by, "bad id!", false); err == nil {
		t.Fatal("CreateApp with invalid ID succeeded")
	}
	if changed != prevChanged {
		t.Fatalf("Changed called on invalid CreateApp: %d -> %d", prevChanged, changed)
	}

	// Pure read queries must NOT pass through writ command layers.
	seen = nil
	if _, err := svc.Apps(ctx); err != nil {
		t.Fatalf("Apps: %v", err)
	}
	if _, err := svc.DeletedApps(ctx); err != nil {
		t.Fatalf("DeletedApps: %v", err)
	}
	if err := svc.CreateApp(ctx, by, "reader", false); err != nil {
		t.Fatalf("CreateApp(reader): %v", err)
	}
	seen = nil
	if _, err := svc.Keys(ctx, "reader"); err != nil {
		t.Fatalf("Keys: %v", err)
	}
	if _, _, err := svc.Webhook(ctx, "reader"); err != nil {
		t.Fatalf("Webhook: %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("read queries invoked command layers: %v", seen)
	}
}
