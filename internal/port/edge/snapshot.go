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

	caller := h.extractCaller(r, appID)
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

func (h *Handler) extractCaller(r *http.Request, appID string) vane.Context {
	c := vane.Context{
		App:           appID,
		Subject:       r.Header.Get("X-Anonymous-Id"),
		Platform:      r.Header.Get("X-Platform"),
		ClientVersion: r.Header.Get("X-Client-Version"),
	}
	if q := r.URL.Query(); q.Get("anonymous_id") != "" && c.Subject == "" {
		c.Subject = q.Get("anonymous_id")
	}
	if auth := r.Header.Get("Authorization"); auth != "" && h.Verifier != nil {
		if ctx, err := h.Verifier.Authenticate(r.Context(), auth); err == nil {
			if id, ok := wardsdk.FromContext(ctx); ok && (id.AppID == "" || id.AppID == appID) {
				c.Subject = id.UserID
				c.Org = id.OrganizationID
				c.Roles = id.Roles
				c.OrgRoles = id.OrganizationRoles
				c.AuthMethod = id.AuthMethod
				if id.Platform != "" {
					c.Platform = id.Platform
				}
			}
		}
	}
	return c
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

// Register mounts edge routes onto mux.
func (h *Handler) Register(mux *http.ServeMux, ingester *Ingester) {
	mux.HandleFunc("GET /v1/edge/apps/{app_id}/envs/{env}/snapshot", h.Snapshot)
	mux.HandleFunc("OPTIONS /v1/edge/apps/{app_id}/envs/{env}/snapshot", h.Snapshot)
	if ingester != nil {
		mux.HandleFunc("POST /v1/edge/apps/{app_id}/events", ingester.Ingest)
		mux.HandleFunc("OPTIONS /v1/edge/apps/{app_id}/events", ingester.Ingest)
	}
}

func isGzip(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip")
}
