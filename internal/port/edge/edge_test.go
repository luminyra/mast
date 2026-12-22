package edge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
)

var errDown = errors.New("dial tcp 10.0.0.5:5432: connection refused")

type downEvents struct{ appevents.Store }

func (downEvents) ResolveAliases(context.Context, string, []string) (map[string]string, error) {
	return nil, errDown
}

type downFlags struct{ appflags.Store }

func (downFlags) LatestRelease(context.Context, string, string) (flagdomain.Release, bool, error) {
	return flagdomain.Release{}, false, errDown
}

type fullLimiter struct{}

func (fullLimiter) Allow(context.Context, string, int) (bool, error) { return false, nil }

// A client told 400 drops its events; told 429 or 5xx it sends them again.
func TestStatusOfFailures(t *testing.T) {
	event := `{"events":[{"name":"viewed","anonymous_id":"a1"}]}`
	many := `{"events":[` + strings.TrimSuffix(strings.Repeat(`{"name":"viewed"},`, appevents.MaxBatchSize+1), ",") + `]}`
	for name, tt := range map[string]struct {
		limiter      appevents.RateLimiter
		method, path string
		body         string
		want         int
	}{
		"events, over the limit":   {fullLimiter{}, "POST", "/v1/edge/apps/shop/events", event, 429},
		"events, database down":    {nil, "POST", "/v1/edge/apps/shop/events", event, 500},
		"events, too many":         {nil, "POST", "/v1/edge/apps/shop/events", many, 400},
		"events, not JSON":         {nil, "POST", "/v1/edge/apps/shop/events", "oops", 400},
		"events, unknown app":      {nil, "POST", "/v1/edge/apps/other/events", event, 404},
		"snapshot, database down":  {nil, "GET", "/v1/edge/apps/shop/envs/prod/snapshot", "", 500},
		"snapshot, no such env ID": {nil, "GET", "/v1/edge/apps/shop/envs/PROD/snapshot", "", 400},
	} {
		h := &Handler{Flags: appflags.New(downFlags{}, nil, nil, nil), AllowedApps: []string{"shop"}}
		mux := http.NewServeMux()
		h.Register(mux, &Ingester{Events: appevents.New(downEvents{}, nil, tt.limiter, nil, nil), Base: h})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body)))
		var out struct{ Error string }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Error == "" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: %s %q", name, w.Header().Get("Content-Type"), w.Body)
		}
		if w.Code != tt.want {
			t.Errorf("%s = %d, want %d", name, w.Code, tt.want)
		}
		if strings.Contains(w.Body.String(), "10.0.0.5") {
			t.Errorf("%s tells the client %s", name, w.Body)
		}
	}
}
