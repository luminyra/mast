// Package edge serves lightweight public HTTP endpoints for Web and Flutter
// (sail) clients: conditional-GET flag snapshots (ETag / 304) and batched
// event ingestion supporting navigator.sendBeacon and gzip compression.
package edge

import (
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/domain/fault"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans"
	"github.com/luminyra/vane"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/apps"
)

// Apps are the apps that mast serves now, which operators change.
type Apps interface {
	// App returns what mast does for an app.
	App(id string) settings.State
}

// Handler serves /v1/edge/apps/{app_id}/envs/{env}/snapshot and /v1/edge/apps/{app_id}/events.
type Handler struct {
	Flags          *appflags.Service
	Verifier       rpc.Verifier // nil without ward
	Apps           Apps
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
	if !h.serves(w, appID) {
		return
	}

	id, known, ok := h.user(w, r, appID) //nolint:contextcheck // r carries it.
	if !ok {
		return
	}
	res, err := h.Flags.Snapshot(r.Context(), appID, env, caller(r, appID, id, known))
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

// serves reports whether mast serves an app, and answers when it does not. A
// client keeps the flags that it has.
func (h *Handler) serves(w http.ResponseWriter, appID string) bool {
	switch app := h.Apps.App(appID); {
	case !app.Served:
		writeError(w, http.StatusNotFound, "unknown app")
	case !app.Enabled:
		writeError(w, http.StatusForbidden, "this app is turned off")
	case app.EventsOnly:
		writeError(w, http.StatusForbidden, "this app has only the platform's events taken")
	default:
		return true
	}
	return false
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
// it is nobody's, and known is false. One whose token does not hold is
// answered here, and ok is false: read as nobody's, it would get the flags of
// somebody else and lose the user's events, where a client told 401 gets
// another token and asks again.
func (h *Handler) user(w http.ResponseWriter, r *http.Request, appID string) (id wardsdk.Identity, known, ok bool) {
	if h.Verifier == nil || r.Header.Get("Authorization") == "" && r.Header.Get(pass.HeaderSignature) == "" {
		return wardsdk.Identity{}, false, true
	}
	ctx, err := h.Verifier.AuthenticateRequest(r)
	switch {
	case errors.Is(err, apps.ErrNotServed): // They are of an app that was deleted: another one.
		return wardsdk.Identity{}, false, true
	case errors.Is(err, seal.ErrKeysUnavailable):
		h.fail(w, r, fault.Unavailable("the access token cannot be checked now"))
		return wardsdk.Identity{}, false, false
	case err != nil:
		writeError(w, http.StatusUnauthorized, "invalid access token")
		return wardsdk.Identity{}, false, false
	}
	id, found := wardsdk.FromContext(ctx)
	if strings.HasPrefix(id.UserID, evdomain.AnonymousPrefix) { // It would be taken for a visitor's.
		writeError(w, http.StatusUnauthorized, "invalid access token")
		return wardsdk.Identity{}, false, false
	}
	return id, found && id.UserID != "" && id.AppID == appID, true
}

// caller returns whom flags are evaluated for: the user when known, or else
// the anonymous ID that the client names, which is never taken for a user's.
func caller(r *http.Request, appID string, id wardsdk.Identity, known bool) vane.Context {
	platform, version := r.Header.Get("X-Platform"), r.Header.Get("X-Client-Version")
	if known {
		return rpc.UserContext(id, appID, platform, version)
	}
	return vane.Context{
		App:           appID,
		Subject:       evdomain.AnonymousSubject(cmp.Or(r.Header.Get("X-Anonymous-Id"), r.URL.Query().Get("anonymous_id"))),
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

// Route is an endpoint of the edge, and who may call it.
type Route struct {
	// Public is open to everybody: whoever asks without a user's token is
	// nobody in particular. The edge knows no keys and no roles, so that a
	// route which does not say so is refused to everybody.
	Public bool
	serve  func(ig *Ingester, w http.ResponseWriter, r *http.Request)
}

func snapshot(ig *Ingester, w http.ResponseWriter, r *http.Request) { ig.Base.Snapshot(w, r) }

// Routes are the endpoints, by method and path.
var Routes = map[string]Route{
	"GET /v1/edge/apps/{app_id}/envs/{env}/snapshot":     {Public: true, serve: snapshot},
	"OPTIONS /v1/edge/apps/{app_id}/envs/{env}/snapshot": {Public: true, serve: snapshot},
	"POST /v1/edge/apps/{app_id}/events":                 {Public: true, serve: (*Ingester).Ingest},
	"OPTIONS /v1/edge/apps/{app_id}/events":              {Public: true, serve: (*Ingester).Ingest},
}

// guarded lets through who may call route.
func guarded(route Route, ingester *Ingester) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !route.Public {
			writeError(w, http.StatusForbidden, "this endpoint does not say who may call it")
			return
		}
		route.serve(ingester, w, r)
	}
}

// Register mounts edge routes onto mux.
func Register(mux *http.ServeMux, ingester *Ingester) {
	for pattern, route := range Routes {
		mux.HandleFunc(pattern, guarded(route, ingester))
	}
}

func isGzip(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Content-Encoding")), "gzip")
}
