package edge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk"
)

var errDown = errors.New("dial tcp 10.0.0.5:5432: connection refused")

type downEvents struct{ appevents.Store }

func (downEvents) ResolveAliases(context.Context, string, []string) (map[string]string, error) {
	return nil, errDown
}

type downFlags struct{ appflags.Store }

func (downFlags) LatestVersion(context.Context, string, string) (int64, error) {
	return 0, errDown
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
		h.Register(mux, &Ingester{Events: appevents.New(downEvents{}, nil, tt.limiter, nil, nil, nil), Base: h})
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

// Behind a gateway that keeps the token to itself, the identity it signed
// says whose events and flags they are.
func TestGatewayIdentity(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: "https://auth.example.com", Apps: []string{"shop", "blog"}, GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)}})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Verifier: verifier}
	for name, tt := range map[string]struct {
		app    string
		change func(http.Header)
		user   string
		err    bool
	}{
		"signed":         {"shop", func(http.Header) {}, "u-1", false},
		"of another app": {"blog", func(http.Header) {}, "", false},
		"changed":        {"shop", func(h http.Header) { h.Set(pass.HeaderSubject, "u-2") }, "", true},
		"unsigned":       {"shop", func(h http.Header) { h.Del(pass.HeaderSignature) }, "", false},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		if err := signer.Write(pass.HeaderCarrier(r.Header), pass.Identity{Issuer: "https://auth.example.com", Subject: "u-1", App: tt.app}); err != nil {
			t.Fatal(err)
		}
		tt.change(r.Header)
		id, ok, err := h.user(r, "shop")
		if ok != (tt.user != "") || ok && id.UserID != tt.user || (err != nil) != tt.err {
			t.Errorf("%s = %+v, %v, %v", name, id, ok, err)
		}
		if got := h.extractCaller(r, "shop").Subject; got != tt.user {
			t.Errorf("%s: flags are for %q, want %q", name, got, tt.user)
		}
	}
}
