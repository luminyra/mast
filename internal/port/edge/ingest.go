package edge

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	appevents "github.com/luminyra/mast/internal/application/events"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/seal"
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
// forwards the batch to application/events.Service. Events are the user's of
// the access token, or without one of nobody known: those that name another
// are rejected.
func (ig *Ingester) Ingest(w http.ResponseWriter, r *http.Request) {
	ig.Base.writeCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	appID := r.PathValue("app_id")
	if len(ig.Base.AllowedApps) > 0 && !slices.Contains(ig.Base.AllowedApps, appID) {
		writeError(w, http.StatusNotFound, "unknown app")
		return
	}

	reader := io.LimitReader(r.Body, maxIngestBodyBytes)
	if isGzip(r) {
		gz, err := gzip.NewReader(reader)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid gzip body")
			return
		}
		defer func() { _ = gz.Close() }()
		reader = io.LimitReader(gz, maxIngestBodyBytes)
	}

	var req edgeBatchRequest
	if err := json.NewDecoder(reader).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	// Not read as nobody's: the user's events would be rejected for good,
	// where a client told 401 gets another token and sends them again.
	id, known, err := ig.Base.user(r, appID) //nolint:contextcheck // r carries it.
	if errors.Is(err, seal.ErrKeysUnavailable) {
		ig.Base.fail(w, r, fault.Unavailable("the access token cannot be checked now"))
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid access token")
		return
	}
	var by appevents.Reporter
	if known {
		by = appevents.Reporter{SubjectID: id.UserID, OrgID: id.OrganizationID}
	}

	batch := make([]evdomain.Event, 0, len(req.Events))
	for _, in := range req.Events {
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
			SubjectID:   in.SubjectID,
			AnonymousID: in.AnonymousID,
			OrgID:       in.OrgID,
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
	res, err := ig.Events.IngestFrom(r.Context(), appID, by, batch, sentAt)
	if err != nil {
		ig.Base.fail(w, r, err)
		return
	}
	body, err := json.Marshal(map[string]any{
		"accepted":     res.Accepted,
		"deduplicated": res.Deduplicated,
		"rejected":     res.Rejected,
		"errors":       res.Errors,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encode failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(body)
}
