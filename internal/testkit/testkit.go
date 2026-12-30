// Package testkit provides an in-memory end-to-end test server for mast
// covering gRPC, HTTP/JSON, edge endpoints (/v1/edge/...), and platform event decoding.
package testkit

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/adapter/audit"
	"github.com/luminyra/mast/internal/adapter/live"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/port/console"
	"github.com/luminyra/mast/internal/port/edge"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/mast/internal/testkit/memory"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/trans/rest"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// ConsoleApp is the harness's ward app of the web console. Users of it, and of
// the apps demo and other, get their tokens from Harness.Token.
const ConsoleApp = "console"

// GatewaySecret is what a gateway in front of the harness signs identities with.
const GatewaySecret = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// Harness runs mast's gRPC, HTTP/JSON, console and edge endpoints in-process
// on memory stores, with a ward that only signs tokens. It serves the apps
// demo and other.
type Harness struct {
	GRPCAddr string
	// HTTPURL and EdgeURL are the same listener.
	HTTPURL string
	EdgeURL string
	OpKey   string
	AppKey  string
	ReadKey string // of staging
	Flags   *appflags.Service
	Events  *appevents.Service
	Exps    *appexp.Service
	// Settings are the use cases that set up apps, over Store, and Live what is
	// in use of them.
	Settings *settings.Service
	Store    *memory.Settings
	Live     *live.Settings
	Secrets  *safe.Keyring

	server *rest.Server
	ward   *httptest.Server
	signer *seal.Signer
}

// Start launches an isolated in-memory mast harness for tests.
func Start() (_ *Harness, err error) {
	const (
		appID  = "demo"
		opKey  = "mo_test_operator_key"
		appKey = "mk_test_demo_key"
		// Of staging, as prod is what a request without one means.
		readKey = "mr_test_demo_key"
	)
	wakeRec, err := wake.New(wake.NewMemory(), wake.Options{Chain: true})
	if err != nil {
		return nil, err
	}
	aud := audit.Wake{R: wakeRec}

	fStore := memory.NewFlags()
	eStore := memory.NewEvents()
	xStore := memory.NewExperiments()

	h := &Harness{
		OpKey: opKey, AppKey: appKey, ReadKey: readKey,
		Flags:  appflags.New(fStore, aud, nil, appflags.NewHub()),
		Events: appevents.New(eStore, nil, nil, nil, memory.IDs("ev"), aud),
	}
	secret, err := safe.ParseKey(safe.GenerateKey())
	if err != nil {
		return nil, err
	}
	if h.Secrets, err = safe.NewKeyring(safe.Key{ID: "1", Secret: secret}); err != nil {
		return nil, err
	}
	h.Exps = appexp.New(xStore, eStore, aud, nil, memory.IDs("exp"))
	defer func() {
		if err != nil {
			h.Close()
		}
	}()

	key, err := seal.GenerateKey("ES256")
	if err != nil {
		return nil, err
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		return nil, err
	}
	keys := http.NewServeMux()
	keys.Handle("GET /.well-known/jwks.json", ring.Handler(time.Minute))
	h.ward = httptest.NewServer(keys)
	if h.signer, err = seal.NewSigner(seal.SignerConfig{Issuer: h.ward.URL, Keys: ring, Type: seal.AccessTokenType}); err != nil {
		return nil, err
	}
	apps := []string{appID, "other"}
	h.Store = memory.NewSettings()
	h.Live = live.New(h.Store, h.Secrets, slog.New(slog.DiscardHandler), nil)
	h.Settings = &settings.Service{Store: h.Store, Secrets: h.Secrets, Audit: aud, Changed: h.Live.Changed}
	by := appflags.Actor{Kind: "system", ID: "test"}
	for _, app := range apps {
		if err := h.Settings.CreateApp(context.Background(), by, app, false); err != nil {
			return nil, err
		}
	}
	for secret, key := range map[string]settings.NewKey{appKey: {Name: "backend", Kind: settings.Publish}, readKey: {Name: "staging", Kind: settings.Read, Env: "staging"}} {
		if _, err := h.Settings.AddKey(context.Background(), by, appID, key, secret); err != nil {
			return nil, err
		}
	}
	if _, err := h.Store.Touch(context.Background()); err != nil {
		return nil, err
	}
	if err := h.Live.Refresh(context.Background()); err != nil {
		return nil, err
	}
	config := ward.VerifierConfig{Issuer: h.ward.URL, GatewaySecrets: []string{GatewaySecret}}
	users := rpc.Users(h.Live, ConsoleApp, config, slog.New(slog.DiscardHandler))
	auth := rpc.NewAuth(h.Live, map[string]string{"ops": opKey}, users)
	auth.ConsoleApp = ConsoleApp
	if auth.Console, err = rpc.ConsoleUsers(ConsoleApp, config); err != nil {
		return nil, err
	}
	// The names that mast takes unless it is configured otherwise.
	auth.ViewerRoles = []string{"mast.viewer", "viewer"}
	auth.EditorRoles = []string{"mast.editor", "editor"}
	auth.PublisherRoles = []string{"mast.publisher", "publisher", "admin", "operator"}
	auth.SettingsRoles = []string{"mast.settings"}

	edgeHandler := &edge.Handler{Flags: h.Flags, Verifier: users, Apps: h.Live, AllowedOrigins: []string{"*"}}
	edges := http.NewServeMux()
	edge.Register(edges, &edge.Ingester{Events: h.Events, Base: edgeHandler})
	consoles := &console.Handler{
		Auth:   auth,
		Login:  &console.Login{Issuer: h.ward.URL, ClientID: ConsoleApp},
		Envs:   func(context.Context, string) ([]string, error) { return nil, nil },
		Logger: slog.New(slog.DiscardHandler),
	}
	h.server = rest.NewServer(rest.ServerOptions{
		GRPCAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0",
		Logger:     slog.New(slog.DiscardHandler),
		Middleware: rpc.Middleware(auth, slog.New(slog.DiscardHandler)),
		Gateway:    rest.Options{ForwardHeaders: ward.GatewayHeaders},
		HTTPMiddleware: []func(http.Handler) http.Handler{
			func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, "/v1/edge/") {
						edges.ServeHTTP(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
			consoles.Wrap,
		},
	})
	for _, register := range []func() error{
		func() error {
			return mastv1.RegisterFlagServiceTrans(h.server.Gateway(), &rpc.Flags{Service: h.Flags, Auth: auth})
		},
		func() error {
			return mastv1.RegisterEventServiceTrans(h.server.Gateway(), &rpc.Events{Service: h.Events, Auth: auth})
		},
		func() error {
			return mastv1.RegisterExperimentServiceTrans(h.server.Gateway(), &rpc.Experiments{Service: h.Exps, Auth: auth})
		},
		func() error {
			return adminv1.RegisterAdminServiceTrans(h.server.Gateway(), &rpc.Admin{Service: h.Settings, Auth: auth, Stale: h.Flags.Stale})
		},
		func() error { return h.server.Start(context.Background()) },
	} {
		if err := register(); err != nil {
			return nil, err
		}
	}
	h.GRPCAddr = h.server.GRPCAddr().String()
	h.HTTPURL = "http://" + h.server.HTTPAddr().String()
	h.EdgeURL = h.HTTPURL
	return h, nil
}

// Token returns an access token as ward gives it to user of app, with their
// roles there.
func (h *Harness) Token(app, user string, roles ...string) (string, error) {
	return h.signer.Sign(context.Background(), seal.Token{Subject: user, Audience: []string{app}, Extra: map[string]any{"roles": roles}})
}

// Close shuts down the test servers.
func (h *Harness) Close() {
	if h.server != nil {
		_ = h.server.Close()
	}
	if h.ward != nil {
		h.ward.Close()
	}
}

// DialGRPC opens an insecure gRPC connection authenticated with key.
func (h *Harness) DialGRPC(key string) (*grpc.ClientConn, error) {
	return grpc.NewClient(h.GRPCAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+key)
			return invoker(ctx, method, req, reply, cc, opts...)
		}),
	)
}
