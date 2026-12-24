// Package testkit provides an in-memory end-to-end test server for mast
// covering gRPC, HTTP/JSON, edge endpoints (/v1/edge/...), and platform event decoding.
package testkit

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/adapter/audit"
	appevents "github.com/luminyra/mast/internal/application/events"
	appexp "github.com/luminyra/mast/internal/application/experiments"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/port/edge"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/mast/internal/testkit/memory"
	transrpc "github.com/luminyra/trans/rpc"
	"github.com/luminyra/wake"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// Harness runs mast's real RPC and Edge servers in-process on memory stores.
type Harness struct {
	GRPCAddr string
	EdgeURL  string
	OpKey    string
	AppKey   string
	ReadKey  string // of staging
	Flags    *appflags.Service
	Events   *appevents.Service
	Exps     *appexp.Service

	grpcSrv *grpc.Server
	edgeSrv *httptest.Server
}

// Start launches an isolated in-memory mast harness for tests.
func Start() (*Harness, error) {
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

	fSvc := appflags.New(fStore, aud, nil, appflags.NewHub())
	eSvc := appevents.New(eStore, nil, nil, nil, memory.IDs("ev"), aud)
	xSvc := appexp.New(xStore, eStore, aud, nil, memory.IDs("exp"))

	auth := rpc.NewAuth([]string{appID}, map[string][]string{appID: {appKey}}, map[string]map[string][]string{appID: {"staging": {readKey}}}, map[string]string{"ops": opKey}, nil)
	_ = slog.Default()

	var lc net.ListenConfig
	lis, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	gs := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		authHeader := ""
		if vals := md.Get("authorization"); len(vals) > 0 {
			authHeader = vals[0]
		}
		ctx, err := auth.Authenticate(ctx, authHeader)
		if err != nil {
			return nil, transrpc.Public(err)
		}
		resp, err := handler(ctx, req)
		if err != nil {
			return nil, transrpc.Public(rpc.ToPublic(err))
		}
		return resp, nil
	}))
	mastv1.RegisterFlagServiceServer(gs, &rpc.Flags{Service: fSvc, Auth: auth})
	mastv1.RegisterEventServiceServer(gs, &rpc.Events{Service: eSvc, Auth: auth})
	mastv1.RegisterExperimentServiceServer(gs, &rpc.Experiments{Service: xSvc, Auth: auth})
	go func() { _ = gs.Serve(lis) }()

	edgeHandler := &edge.Handler{Flags: fSvc, AllowedApps: []string{appID}, AllowedOrigins: []string{"*"}}
	edgeIngester := &edge.Ingester{Events: eSvc, Base: edgeHandler}
	mux := http.NewServeMux()
	edgeHandler.Register(mux, edgeIngester)
	es := httptest.NewServer(mux)

	return &Harness{
		GRPCAddr: lis.Addr().String(),
		EdgeURL:  es.URL,
		OpKey:    opKey,
		AppKey:   appKey,
		ReadKey:  readKey,
		Flags:    fSvc,
		Events:   eSvc,
		Exps:     xSvc,
		grpcSrv:  gs,
		edgeSrv:  es,
	}, nil
}

// Close shuts down the test servers.
func (h *Harness) Close() {
	h.grpcSrv.Stop()
	h.edgeSrv.Close()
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
