package edge

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appevents "github.com/luminyra/mast/internal/application/events"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/static"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk/go"
)

var errDown = errors.New("dial tcp 10.0.0.5:5432: connection refused")

type downEvents struct{ appevents.Store }

func (downEvents) GetSchema(context.Context, string, string) (events.Schema, bool, error) {
	return events.Schema{}, false, errDown
}

type downFlags struct{ appflags.Store }

func (downFlags) Latest(context.Context, string, string) (appflags.Latest, error) {
	return appflags.Latest{}, errDown
}

type fullLimiter struct{}

func (fullLimiter) Allow(context.Context, appevents.Limit, string, int) (bool, error) {
	return false, nil
}

// A client told 400 drops its events; told 429 or 5xx it sends them again.
func TestStatusOfFailures(t *testing.T) {
	event := `{"events":[{"event_id":"1","name":"viewed","anonymous_id":"a1"}]}`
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
		h := &Handler{Flags: appflags.New(downFlags{}, nil, nil, nil), Apps: static.New("shop")}
		mux := http.NewServeMux()
		Register(mux, &Ingester{Events: appevents.New(downEvents{}, nil, tt.limiter, nil, nil, nil), Base: h})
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
	request := func() *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
		r.Header.Set("X-Anonymous-Id", "u-3")
		return r
	}
	for name, tt := range map[string]struct {
		app     string
		change  func(http.Header)
		user    string // empty is nobody
		refused bool
	}{
		"signed":         {"shop", func(http.Header) {}, "u-1", false},
		"for a visitor":  {"shop", nil, "", true},
		"of another app": {"blog", func(http.Header) {}, "", false},
		"changed":        {"shop", func(h http.Header) { h.Set(pass.HeaderSubject, "u-2") }, "", true},
		"unsigned":       {"shop", func(h http.Header) { h.Del(pass.HeaderSignature) }, "", false},
	} {
		r, w := request(), httptest.NewRecorder()
		subject := "u-1"
		if tt.change == nil { // Signed all right, but no user has such an ID.
			subject, tt.change = "anon:u-3", func(http.Header) {}
		}
		if err := signer.Write(pass.HeaderCarrier(r.Header), pass.Identity{Issuer: "https://auth.example.com", Subject: subject, App: tt.app}); err != nil {
			t.Fatal(err)
		}
		tt.change(r.Header)
		id, known, ok := h.user(w, r, "shop")
		if known != (tt.user != "") || known && id.UserID != tt.user || ok == tt.refused || tt.refused != (w.Code == http.StatusUnauthorized) {
			t.Errorf("%s = %+v, %v, %v, answered %d", name, id, known, ok, w.Code)
		}
		if got := caller(r, "shop", id, known).Subject; got != cmp.Or(tt.user, "anon:u-3") {
			t.Errorf("%s: flags are for %q, want %q", name, got, tt.user)
		}
	}
	if got := caller(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil), "shop", ward.Identity{}, false).Subject; got != "" {
		t.Errorf("without any ID, flags are for %q", got)
	}
}

// While ward's keys cannot be had, nobody can say whose request it is: 503,
// for the client to come again, and not the answer for nobody.
func TestKeysUnavailable(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: down.URL, Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	token, err := signer.Sign(t.Context(), seal.Token{Subject: "u-1", Audience: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: down.URL, Apps: []string{"shop"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Apps: static.New("shop"), Flags: appflags.New(downFlags{}, nil, nil, nil), Verifier: verifier, Logger: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	Register(mux, &Ingester{Events: appevents.New(downEvents{}, nil, nil, nil, nil, nil), Base: h})
	for _, target := range []string{"GET /v1/edge/apps/shop/envs/prod/snapshot", "POST /v1/edge/apps/shop/events"} {
		for authorization, want := range map[string]int{"Bearer " + token: http.StatusServiceUnavailable, "Bearer nonsense": http.StatusUnauthorized} {
			method, path, _ := strings.Cut(target, " ")
			r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(`{"events":[{"name":"viewed","anonymous_id":"a"}]}`))
			r.Header.Set("Authorization", authorization)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != want || !strings.Contains(w.Body.String(), "access token") || strings.Contains(w.Body.String(), down.URL) {
				t.Errorf("%s = %d %s, want %d", target, w.Code, w.Body, want)
			}
		}
	}
}

// A route that does not say who may call it is refused to everybody.
func TestUndeclaredRoutesAreRefused(t *testing.T) {
	served := false
	route := Route{serve: func(*Ingester, http.ResponseWriter, *http.Request) { served = true }}
	w := httptest.NewRecorder()
	guarded(route, nil)(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if w.Code != http.StatusForbidden || served {
		t.Errorf("an undeclared route = %d, served %v", w.Code, served)
	}
	route.Public = true
	if guarded(route, nil)(httptest.NewRecorder(), nil); !served {
		t.Error("a public route is not served")
	}
}

func TestAddress(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.1:1234":                "192.0.2.1",
		"[::ffff:192.0.2.1]:1234":       "192.0.2.1",
		"[2001:db8:1:2:3:4:5:6]:1234":   "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::1%en0]:80": "2001:db8:1:2::/64",
		"@":                             "@",
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if got := address(r); got != want {
			t.Errorf("address of %s = %s, want %s", remote, got, want)
		}
	}
}

func TestIngestSingleBatch(t *testing.T) {
	const event = `{"events":[{"event_id":"1","name":"viewed","anonymous_id":"a1"}]}`
	limit := event + strings.Repeat(" ", maxIngestBodyBytes-len(event))
	encode := func(in string, level int) string {
		var b bytes.Buffer
		z, err := gzip.NewWriterLevel(&b, level)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := z.Write([]byte(in)); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	compress := func(in string) string { return encode(in, gzip.DefaultCompression) }
	broken := []byte(compress(event))
	broken[len(broken)-8] ^= 1
	mux := http.NewServeMux()
	Register(mux, &Ingester{Events: appevents.New(downEvents{}, nil, fullLimiter{}, nil, nil, nil), Base: &Handler{Apps: static.New("shop")}})
	for name, tt := range map[string]struct {
		body, encoding string
		want           int
	}{
		"sendBeacon":         {event, "", 429},
		"at limit":           {limit, "", 429},
		"oversized":          {limit + " ", "", 400},
		"second value":       {event + " {}", "", 400},
		"trailing junk":      {event + "!", "", 400},
		"gzip":               {compress(event), "gzip", 429},
		"gzip at limit":      {compress(limit), "gzip", 429},
		"wire too large":     {encode(limit, gzip.NoCompression), "gzip", 400},
		"expanded too large": {compress(limit + " "), "gzip", 400},
		"broken checksum":    {string(broken), "gzip", 400},
	} {
		r := httptest.NewRequestWithContext(t.Context(), "POST", "/v1/edge/apps/shop/events", strings.NewReader(tt.body))
		r.Header.Set("Content-Type", "text/plain")
		r.Header.Set("Content-Encoding", tt.encoding)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Errorf("%s: got %d, want %d", name, w.Code, tt.want)
		}
	}
}
