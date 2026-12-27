// Package console serves what mast's web console needs besides the RPCs:
// where to sign in, who signed in and what they may do, and how the service
// is set up for an app. Its answers never carry a secret.
package console

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"

	"github.com/luminyra/mast/internal/application/events"
	"github.com/luminyra/mast/internal/domain/fault"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/trans"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc/metadata"
)

// DefaultEnvs are the environments every app has, used or not.
var DefaultEnvs = []string{"dev", "staging", "prod"}

// Login is where people sign in to the console.
type Login struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
}

// Me is who sent a request, and what they may do in which apps.
type Me struct {
	Subject string   `json:"subject"`
	Name    string   `json:"name"`
	Role    string   `json:"role"`
	Via     string   `json:"via"` // "ward" or "key"
	Apps    []string `json:"apps"`
	// Settings says that they may set up apps, through AdminService.
	Settings bool `json:"settings"`
}

// Settings is how the service is set up, read from its configuration, and the
// environments of one app. What else is the app's, AdminService has. Durations are written as Go writes them, such as "1m0s".
type Settings struct {
	Envs      []string   `json:"envs"`
	Stream    Stream     `json:"stream"`
	Platforms []Platform `json:"platforms"`
	Archive   Archive    `json:"archive"`
	Rollup    Rollup     `json:"rollup"`
	Limits    Limits     `json:"limits"`
}

// Stream is where mast publishes its own events.
type Stream struct {
	Enabled       bool   `json:"enabled"`
	Name          string `json:"name"`
	SubjectPrefix string `json:"subjectPrefix"`
}

// Platform is a stream of another Luminyra service whose events mast takes.
type Platform struct {
	Name          string `json:"name"`
	Stream        string `json:"stream"`
	SubjectPrefix string `json:"subjectPrefix"`
	Env           string `json:"env"`
}

// Archive is where events go once they are cold.
type Archive struct {
	Enabled   bool   `json:"enabled"`
	Kind      string `json:"kind"` // "dir" or "bucket"
	Location  string `json:"location"`
	Every     string `json:"every"`
	HotMaxAge string `json:"hotMaxAge"`
}

// Rollup is how often the hours and the days of metric series are counted.
type Rollup struct {
	Every    string `json:"every"`
	DayEvery string `json:"dayEvery"`
}

// Limits is how many events an app's backend may send in a window, and all of
// its users and visitors together, and how many each of those.
type Limits struct {
	IngestPerWindow   int    `json:"ingestPerWindow"`
	UsersPerWindow    int    `json:"usersPerWindow"`
	VisitorsPerWindow int    `json:"visitorsPerWindow"`
	ClientPerWindow   int    `json:"clientPerWindow"`
	Window            string `json:"window"`
}

// Handler serves the console's endpoints.
type Handler struct {
	Auth    *rpc.Auth
	Funnels events.FunnelReader
	// Login is nil when no ward signs people in.
	Login *Login
	// Settings is how the service is set up; its Envs are filled in by the
	// handler.
	Settings Settings
	// Envs lists the environments an app has data in or keys for.
	Envs   func(ctx context.Context, app string) ([]string, error)
	Logger *slog.Logger
}

// Route is an endpoint of the console, and who may call it.
type Route struct {
	// Public is open to everybody, without a credential.
	Public bool
	// Access is as for an RPC.
	Access rpc.Access
	serve  func(h *Handler, w http.ResponseWriter, r *http.Request)
}

// Routes are the endpoints, by method and path.
var Routes = map[string]Route{
	"POST /v1/apps/{app_id}/metrics:funnel": {Access: rpc.Access{Role: rpc.Viewer}, serve: (*Handler).funnel},
	"GET /v1/login":                         {Public: true, serve: (*Handler).login},
	"GET /v1/me":                            {Access: rpc.Access{Role: rpc.Viewer}, serve: (*Handler).me},
	"GET /v1/apps/{app_id}/settings":        {Access: rpc.Access{Role: rpc.Viewer}, serve: (*Handler).settings},
}

// Wrap answers the console's endpoints and passes every other request on.
func (h *Handler) Wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	for pattern, route := range Routes {
		mux.HandleFunc(pattern, h.guarded(route))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" && (r.Method == http.MethodGet || r.Method == http.MethodPost) {
			mux.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) login(w http.ResponseWriter, _ *http.Request) {
	h.write(w, map[string]*Login{"ward": h.Login})
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	caller, err := h.Auth.Caller(r.Context(), rpc.Viewer)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.write(w, Me{Subject: caller.ID, Name: caller.Name, Role: caller.Role, Via: caller.Via, Apps: caller.Apps, Settings: caller.Settings})
}

func (h *Handler) funnel(w http.ResponseWriter, r *http.Request) {
	var q events.Funnel
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
		h.fail(w, r, fault.Invalid("invalid funnel request", nil))
		return
	}
	if err := q.Validate(); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.Funnels == nil {
		h.fail(w, r, fault.Unavailable("funnel data unavailable"))
		return
	}
	steps, err := h.Funnels.QueryFunnel(r.Context(), r.PathValue("app_id"), q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.write(w, map[string][]events.FunnelStep{"steps": steps})
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app_id")
	used, err := h.Envs(r.Context(), app)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := h.Settings
	out.Envs = slices.Clone(DefaultEnvs)
	for _, env := range used {
		if flagdomain.ValidateEnv(env) == nil && !slices.Contains(out.Envs, env) {
			out.Envs = append(out.Envs, env)
		}
	}
	h.write(w, out)
}

// guarded lets through who may call route. It reads the caller as the RPCs
// do, from the bearer token or the identity a gateway in front signed, into
// the request's context.
func (h *Handler) guarded(route Route) http.HandlerFunc {
	if route.Public {
		return func(w http.ResponseWriter, r *http.Request) { route.serve(h, w, r) }
	}
	return func(w http.ResponseWriter, r *http.Request) {
		md := metadata.MD{}
		for _, name := range ward.GatewayHeaders {
			if v := r.Header.Values(name); len(v) > 0 {
				md.Set(name, v...)
			}
		}
		ctx, err := h.Auth.Authenticate(metadata.NewIncomingContext(r.Context(), md), r.Header.Get("Authorization"))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if app := r.PathValue("app_id"); app != "" {
			_, err = h.Auth.Check(ctx, route.Access, app)
		} else {
			_, err = h.Auth.Caller(ctx, route.Access.Role)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		route.serve(h, w, r.WithContext(ctx))
	}
}

func (h *Handler) write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		h.Logger.Warn("console response not written", slog.Any("error", err))
	}
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	err = rpc.ToPublic(err)
	if trans.Public(err).Status >= http.StatusInternalServerError {
		h.Logger.ErrorContext(r.Context(), "console request failed", slog.String("path", r.URL.Path), slog.Any("error", err))
	}
	trans.WriteError(w, r, err)
}
