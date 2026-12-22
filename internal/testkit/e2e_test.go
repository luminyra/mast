package testkit_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/luminyra/dove"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/mast/internal/testkit"
)

func TestEndToEndFlagsEdgeAndExperiments(t *testing.T) {
	ctx := context.Background()
	h, err := testkit.Start()
	if err != nil {
		t.Fatalf("testkit.Start: %v", err)
	}
	defer h.Close()

	conn, err := h.DialGRPC(h.OpKey)
	if err != nil {
		t.Fatalf("DialGRPC: %v", err)
	}
	defer func() { _ = conn.Close() }()

	flagClient := mastv1.NewFlagServiceClient(conn)
	eventClient := mastv1.NewEventServiceClient(conn)
	expClient := mastv1.NewExperimentServiceClient(conn)

	// 1. Publish a split A/B flag release.
	doc := `{"flags":{"checkout-v2":{"type":"string","variants":{"control":"classic","treatment":"one-page"},"default":"control","rules":[{"id":"ab","percent":100,"split":[{"variant":"control","weight":50},{"variant":"treatment","weight":50}]}]}}}`
	rel, err := flagClient.PublishRelease(ctx, &mastv1.PublishReleaseRequest{
		AppId:        "demo",
		Env:          "prod",
		Comment:      "launch checkout experiment",
		DocumentJson: doc,
	})
	if err != nil || rel.GetVersion() != 1 {
		t.Fatalf("PublishRelease = (%+v, %v)", rel, err)
	}

	// 2. Verify Edge Snapshot with ETag and 304 Not Modified.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.EdgeURL+"/v1/edge/apps/demo/envs/prod/snapshot?anonymous_id=anon-1", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("edge snapshot: %v", err)
	}
	etag := resp.Header.Get("ETag")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || etag == "" {
		t.Fatalf("unexpected edge snapshot status=%d etag=%q", resp.StatusCode, etag)
	}
	req304, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.EdgeURL+"/v1/edge/apps/demo/envs/prod/snapshot?anonymous_id=anon-1", nil)
	req304.Header.Set("If-None-Match", etag)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatalf("edge snapshot 304: %v", err)
	}
	_ = resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", resp304.StatusCode)
	}

	// 3. Create & start an experiment bound to checkout-v2.
	exp, err := expClient.CreateExperiment(ctx, &mastv1.CreateExperimentRequest{
		AppId:          "demo",
		Env:            "prod",
		Name:           "Checkout One-Page Test",
		FlagKey:        "checkout-v2",
		ControlVariant: "control",
		ExpectedWeights: []*mastv1.VariantWeight{
			{Variant: "control", Weight: 50},
			{Variant: "treatment", Weight: 50},
		},
		PrimaryMetric: &mastv1.MetricDefinition{
			Name:      "payment_conversion",
			EventName: "till.payment.succeeded",
			Kind:      mastv1.MetricKind_METRIC_KIND_CONVERSION,
		},
	})
	if err != nil {
		t.Fatalf("CreateExperiment: %v", err)
	}
	if _, err := expClient.StartExperiment(ctx, &mastv1.StartExperimentRequest{AppId: "demo", Env: "prod", Id: exp.GetId()}); err != nil {
		t.Fatalf("StartExperiment: %v", err)
	}

	// 4. Send gzipped batch of exposures + conversions through Edge /v1/edge/apps/demo/events.
	now := time.Now().UTC().Add(time.Second)
	var edgeEvents []map[string]any
	for i := range 100 {
		ctrlUser := fmt.Sprintf("u-ctrl-%d", i)
		treatUser := fmt.Sprintf("u-treat-%d", i)
		edgeEvents = append(edgeEvents,
			map[string]any{"name": "$mast.exposure", "env": "prod", "subject_id": ctrlUser, "properties": map[string]any{"flag": "checkout-v2", "variant": "control"}, "occurred_at": now},
			map[string]any{"name": "$mast.exposure", "env": "prod", "subject_id": treatUser, "properties": map[string]any{"flag": "checkout-v2", "variant": "treatment"}, "occurred_at": now},
		)
		if i < 10 {
			edgeEvents = append(edgeEvents, map[string]any{"name": "till.payment.succeeded", "env": "prod", "subject_id": ctrlUser, "value": 19.99, "occurred_at": now.Add(time.Second)})
		}
		if i < 30 {
			edgeEvents = append(edgeEvents, map[string]any{"name": "till.payment.succeeded", "env": "prod", "subject_id": treatUser, "value": 19.99, "occurred_at": now.Add(time.Second)})
		}
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if err := json.NewEncoder(gz).Encode(map[string]any{"events": edgeEvents}); err != nil {
		t.Fatalf("encode edge batch: %v", err)
	}
	_ = gz.Close()

	ingReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, h.EdgeURL+"/v1/edge/apps/demo/events", &gzBuf)
	ingReq.Header.Set("Content-Type", "text/plain") // simulates navigator.sendBeacon
	ingReq.Header.Set("Content-Encoding", "gzip")
	ingResp, err := http.DefaultClient.Do(ingReq)
	if err != nil {
		t.Fatalf("edge ingest: %v", err)
	}
	_ = ingResp.Body.Close()
	if ingResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d", ingResp.StatusCode)
	}

	// 5. Query experiment results & verify statistical significance and balanced SRM.
	res, err := expClient.GetExperimentResults(ctx, &mastv1.GetExperimentResultsRequest{
		AppId: "demo",
		Env:   "prod",
		Id:    exp.GetId(),
	})
	if err != nil {
		t.Fatalf("GetExperimentResults: %v", err)
	}
	if res.GetSrm().GetMismatch() || res.GetSrm().GetTotalExposures() != 200 {
		t.Fatalf("unexpected SRM: %+v", res.GetSrm())
	}
	treatStats := res.GetPrimary().GetVariants()[1]
	if !treatStats.GetSignificant() || treatStats.GetConversions() != 30 {
		t.Fatalf("expected significant treatment lift, got %+v", treatStats)
	}

	// 6. Verify wake audit entries recorded both release and experiment actions.
	auditResp, err := flagClient.ListAudit(ctx, &mastv1.ListAuditRequest{AppId: "demo", PageSize: 20})
	if err != nil || len(auditResp.GetEntries()) < 3 {
		t.Fatalf("ListAudit = (%d entries, %v)", len(auditResp.GetEntries()), err)
	}

	// 7. Verify platform event decoding for till payment event.
	tillPayload := []byte(`{"type":"payment.succeeded","appId":"demo","timestamp":"2026-12-23T01:00:00Z","data":{"payment":{"customerId":"u-99","amount":4999}}}`)
	decoded, ok := platform.DecodePlatformEvent("till", "prod", dove.Message{ID: "msg-1", Payload: tillPayload})
	if !ok || decoded.Name != "till.payment.succeeded" || decoded.SubjectID != "u-99" || decoded.Value == nil || *decoded.Value != 4999 {
		t.Fatalf("DecodePlatformEvent = (%+v, %v)", decoded, ok)
	}
	_ = eventClient
}
