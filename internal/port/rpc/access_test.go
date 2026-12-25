package rpc

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/testkit/static"
	"github.com/luminyra/trans/rest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// A read-only key is refused by the name of the RPC, before the handler: a
// new one that forgets to check its caller is closed to it all the same. The
// handlers here check nothing and answer Unimplemented.
func TestReadOnlyKeyIsRefusedBeforeTheHandler(t *testing.T) {
	auth := NewAuth(static.New("shop").Publish("shop", "mk_shop").Read("shop", "prod", "mr_shop"), map[string]string{"ops": "mo_ops"}, nil)
	s := rest.NewServer(rest.ServerOptions{GRPCAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0", Logger: slog.New(slog.DiscardHandler), Middleware: Middleware(auth, slog.New(slog.DiscardHandler))})
	for _, err := range []error{
		mastv1.RegisterFlagServiceTrans(s.Gateway(), mastv1.UnimplementedFlagServiceServer{}),
		mastv1.RegisterEventServiceTrans(s.Gateway(), mastv1.UnimplementedEventServiceServer{}),
		mastv1.RegisterExperimentServiceTrans(s.Gateway(), mastv1.UnimplementedExperimentServiceServer{}),
		adminv1.RegisterAdminServiceTrans(s.Gateway(), adminv1.UnimplementedAdminServiceServer{}),
		s.Start(t.Context()),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = s.Close() })
	conn, err := grpc.NewClient(s.GRPCAddr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	may := []string{"PollRelease", "Snapshot", "Evaluate", "ReportInstance", "IngestEvents", "AliasIdentity"}
	called := 0
	for _, service := range []grpc.ServiceDesc{mastv1.FlagService_ServiceDesc, mastv1.EventService_ServiceDesc, mastv1.ExperimentService_ServiceDesc, adminv1.AdminService_ServiceDesc} {
		for _, method := range service.Methods {
			called++
			name := "/" + service.ServiceName + "/" + method.MethodName
			call := func(key string) error {
				ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+key)
				return conn.Invoke(ctx, name, &emptypb.Empty{}, &emptypb.Empty{})
			}
			want := codes.PermissionDenied
			if slices.Contains(may, method.MethodName) {
				want = codes.Unimplemented
			}
			err := call("mr_shop")
			if status.Code(err) != want || want == codes.PermissionDenied && !strings.Contains(err.Error(), "This key is read-only") {
				t.Errorf("%s with an mr_ key = %v, want %s", name, err, want)
			}
			// How mast is set up is for people alone.
			people := service.ServiceName == adminv1.AdminService_ServiceDesc.ServiceName
			for key, want := range map[string]codes.Code{"mk_shop": map[bool]codes.Code{true: codes.PermissionDenied, false: codes.Unimplemented}[people], "mo_ops": codes.Unimplemented} {
				if err := call(key); status.Code(err) != want {
					t.Errorf("%s with %s = %v, want %s", name, key, err, want)
				}
			}
		}
	}
	if called < 38 {
		t.Errorf("%d RPCs called, want all", called)
	}

	// REST calls the handlers without a network, and is held to the same.
	for _, tt := range []struct {
		method, path, key string
		status            int
		want              string
	}{
		{"GET", "/envs/prod/draft", "mr_shop", http.StatusForbidden, "MAST_READ_ONLY_KEY"},
		{"GET", "/envs/prod/draft", "mk_shop", http.StatusNotImplemented, ""},
		{"POST", "/envs/prod:evaluate", "mr_shop", http.StatusNotImplemented, ""},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tt.method, "http://"+s.HTTPAddr().String()+"/v1/apps/shop"+tt.path, strings.NewReader("{}"))
		req.RequestURI = ""
		req.Header.Set("Authorization", "Bearer "+tt.key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != tt.status || !strings.Contains(string(body), tt.want) {
			t.Errorf("%s %s with %s = %d %s, %v, want %d %s", tt.method, tt.path, tt.key, resp.StatusCode, body, err, tt.status, tt.want)
		}
	}
}
