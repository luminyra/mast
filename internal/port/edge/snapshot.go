// Package edge serves lightweight public HTTP endpoints for Web and Flutter
// (sail) clients: conditional-GET flag snapshots (ETag / 304) and batched
// event ingestion supporting navigator.sendBeacon and gzip compression.
package edge

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans"
	"github.com/luminyra/vane"
	wardsdk "github.com/luminyra/ward/sdk"
)

// Handler serves /v1/edge/apps/{app_id}/envs/{env}/snapshot and /v1/edge/apps/{app_id}/events.
type Handler struct {
	Flags          *appflags.Service
	Verifier       *wardsdk.Verifier
	AllowedApps    []string
	AllowedOrigins []string
	Logger         *slog.Logger
}

// Snapshot serves GET /v1/edge/apps/{app_id}/envs/{env}/snapshot with ETag caching.
func (h *Handler) Snapshot(w http.ResponseWriter, r *http.Request) {
	h.writeCORS(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	appID := r.PathValue("app_id")
	env := r.PathValue("env")
	if env == "" {
		env = "prod"
	}
	if len(h.AllowedApps) > 0 && !slices.Contains(h.AllowedApps, appID) {
		writeError(w, http.StatusNotFound, "unknown app")
		return
	}

	caller := h.extractCaller(r, appID) //nolint:contextcheck // r carries it.
	res, err := h.Flags.Snapshot(r.Context(), appID, env, caller)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", res.ETag)
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	if r.Header.Get("If-None-Match") == res.ETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body, err := json.Marshal(map[string]any{
		"release_version": res.ReleaseVersion,
		"etag":            res.ETag,
		"flags":           res.Flags,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encode failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// fail answers with the status that err stands for: 429 over the rate limit,
// 400 for a request that will never do, and 5xx, which is logged, when it is
// mast that failed.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	p := trans.Public(rpc.ToPublic(err))
	if p.Status >= http.StatusInternalServerError {
		cmp.Or(h.Logger, slog.Default()).ErrorContext(r.Context(), "edge request failed", slog.String("path", r.URL.Path), slog.Any("error", err))
	}
	writeError(w, p.Status, p.Message)
}

func writeError(w http.ResponseWriter, status int, message string) {
	_ = trans.WriteJSON(w, status, map[string]string{"error": message})
}

// user returns whose request r is, by their access token or the identity that
// a gateway in front signed. Without either, and with those of another app,
// it is nobody's. The error is of a token that does not hold.
func (h *Handler) user(r *http.Request, appID string) (wardsdk.Identity, bool, error) {
	if h.Verifier == nil || r.Header.Get("Authorization") == "" && r.Header.Get(pass.HeaderSignature) == "" {
		return wardsdk.Identity{}, false, nil
	}
	ctx, err := h.Verifier.AuthenticateRequest(r)
	if err != nil {
		return wardsdk.Identity{}, false, err
	}
	id, ok := wardsdk.FromContext(ctx)
	return id, ok && id.UserID != "" && id.AppID == appID, nil
}

// extractCaller returns whom flags are evaluated for: the user, or else the
// anonymous ID that the client names.
func (h *Handler) extractCaller(r *http.Request, appID string) vane.Context {
	platform, version := r.Header.Get("X-Platform"), r.Header.Get("X-Client-Version")
	if id, ok, err := h.user(r, appID); ok && err == nil {
		return rpc.UserContext(id, appID, platform, version)
	}
	return vane.Context{
		App:           appID,
		Subject:       cmp.Or(r.Header.Get("X-Anonymous-Id"), r.URL.Query().Get("anonymous_id")),
		Platform:      platform,
		ClientVersion: version,
	}
}

func (h *Handler) writeCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	if len(h.AllowedOrigins) == 0 || slices.Contains(h.AllowedOrigins, "*") || slices.Contains(h.AllowedOrigins, origin) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Content-Encoding, X-Anonymous-Id, X-Platform, X-Client-Version, If-None-Match")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	}
}

// Routes are the endpoints, by method and path. All are open to everybody:
// whoever asks without a user's token is nobody in particular.
func (h *Handler) Routes(ingester *Ingester) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /v1/edge/apps/{app_id}/envs/{env}/snapshot":     h.Snapshot,
		"OPTIONS /v1/edge/apps/{app_id}/envs/{env}/snapshot": h.Snapshot,
		"POST /v1/edge/apps/{app_id}/events":                 ingester.Ingest,
		"OPTIONS /v1/edge/apps/{app_id}/events":              ingester.Ingest,
	}
}

// Register mounts edge routes onto mux.
func (h *Handler) Register(mux *http.ServeMux, ingester *Ingester) {
	for pattern, handler := range h.Routes(ingester) {
		mux.HandleFunc(pattern, handler)
	}
}

func isGzip(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip")
}
