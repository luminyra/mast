package edge

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	wardsdk "github.com/luminyra/ward/sdk"
)

const maxIngestBodyBytes = 1 << 20 // 1 MiB per batch

// Ingester serves POST /v1/edge/apps/{app_id}/events for Web (including
// navigator.sendBeacon text/plain) and Flutter/Dart clients.
type Ingester struct {
	Events *appevents.Service
	Base   *Handler
}

type edgeBatchRequest struct {
	SentAt *time.Time       `json:"sent_at,omitempty"`
	Events []edgeEventInput `json:"events"`
}

type edgeEventInput struct {
	EventID     string         `json:"event_id,omitempty"`
	Env         string         `json:"env,omitempty"`
	Name        string         `json:"name"`
	SubjectID   string         `json:"subject_id,omitempty"`
	AnonymousID string         `json:"anonymous_id,omitempty"`
	OrgID       string         `json:"org_id,omitempty"`
	Source      string         `json:"source,omitempty"`
	Value       *float64       `json:"value,omitempty"`
	Properties  map[string]any `json:"properties,omitempty"`
	OccurredAt  *time.Time     `json:"occurred_at,omitempty"`
}

// Ingest decodes JSON (or gzip-compressed JSON / sendBeacon text/plain) and
// forwards the batch to application/events.Service.
func (ig *Ingester) Ingest(w http.ResponseWriter, r *http.Request) {
	if ig.Base != nil {
		ig.Base.writeCORS(w, r)
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	appID := r.PathValue("app_id")
	if ig.Base != nil && len(ig.Base.AllowedApps) > 0 && !slices.Contains(ig.Base.AllowedApps, appID) {
		http.Error(w, `{"error":"unknown app"}`, http.StatusNotFound)
		return
	}

	reader := io.LimitReader(r.Body, maxIngestBodyBytes)
	if isGzip(r) {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			http.Error(w, `{"error":"invalid gzip body"}`, http.StatusBadRequest)
			return
		}
		defer func() { _ = gz.Close() }()
		reader = io.LimitReader(gz, maxIngestBodyBytes)
	}

	var req edgeBatchRequest
	if err := json.NewDecoder(reader).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid json body"}`, http.StatusBadRequest)
		return
	}

	var authSubject, authOrg string
	if ig.Base != nil && ig.Base.Verifier != nil {
		if auth := r.Header.Get("Authorization"); auth != "" {
			if ctx, err := ig.Base.Verifier.Authenticate(r.Context(), auth); err == nil {
				if id, ok := wardsdk.FromContext(ctx); ok && (id.AppID == "" || id.AppID == appID) {
					authSubject = id.UserID
					authOrg = id.OrganizationID
				}
			}
		}
	}

	batch := make([]evdomain.Event, 0, len(req.Events))
	for _, in := range req.Events {
		subj := in.SubjectID
		if authSubject != "" {
			subj = authSubject
		}
		org := in.OrgID
		if authOrg != "" && org == "" {
			org = authOrg
		}
		src := in.Source
		if src == "" {
			src = "edge"
		}
		var occ time.Time
		if in.OccurredAt != nil {
			occ = *in.OccurredAt
		}
		batch = append(batch, evdomain.Event{
			EventID:     in.EventID,
			Env:         in.Env,
			Name:        in.Name,
			SubjectID:   subj,
			AnonymousID: in.AnonymousID,
			OrgID:       org,
			Source:      src,
			Value:       in.Value,
			Properties:  in.Properties,
			OccurredAt:  occ,
		})
	}
	var sentAt time.Time
	if req.SentAt != nil {
		sentAt = *req.SentAt
	}
	res, err := ig.Events.IngestBatch(r.Context(), appID, batch, sentAt)
	if err != nil {
		http.Error(w, `{"error":"ingest failed"}`, http.StatusBadRequest)
		return
	}
	body, err := json.Marshal(map[string]any{
		"accepted":     res.Accepted,
		"deduplicated": res.Deduplicated,
		"rejected":     res.Rejected,
		"errors":       res.Errors,
	})
	if err != nil {
		http.Error(w, `{"error":"encode failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(body)
}
