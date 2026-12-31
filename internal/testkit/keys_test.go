package testkit_test

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/testkit"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

func start(t *testing.T) (h *testkit.Harness, app, read *grpc.ClientConn) {
	t.Helper()
	h, err := testkit.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	dial := func(key string) *grpc.ClientConn {
		conn, err := h.DialGRPC(key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	return h, dial(h.AppKey), dial(h.ReadKey)
}

// Every RPC there is, those of the future included, refuses a read-only key
// unless it is one that syncs, evaluates or reports.
func TestWhatAReadOnlyKeyMayCall(t *testing.T) {
	_, app, read := start(t)
	may := []string{"PollRelease", "Snapshot", "Evaluate", "ReportInstance", "IngestEvents", "AliasIdentity"}
	called := 0
	for _, file := range []protoreflect.FileDescriptor{mastv1.File_mast_v1_flag_proto, mastv1.File_mast_v1_event_proto, mastv1.File_mast_v1_experiment_proto} {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				call := func(conn *grpc.ClientConn, appID, env string) codes.Code {
					in := dynamicpb.NewMessage(method.Input())
					for name, value := range map[protoreflect.Name]any{"app_id": appID, "env": env, "wait_seconds": int32(1)} {
						if f := method.Input().Fields().ByName(name); f != nil {
							in.Set(f, protoreflect.ValueOf(value))
						}
					}
					return status.Code(conn.Invoke(t.Context(), "/"+string(service.FullName())+"/"+string(method.Name()), in, dynamicpb.NewMessage(method.Output())))
				}
				called++
				allowed := slices.Contains(may, string(method.Name()))
				if got := call(read, "demo", "staging"); (got != codes.PermissionDenied) != allowed {
					t.Errorf("%s with a read-only key = %s, allowed %v", method.Name(), got, allowed)
				}
				if got := call(read, "other", "staging"); got != codes.PermissionDenied {
					t.Errorf("%s of another app with a read-only key = %s", method.Name(), got)
				}
				if method.Input().Fields().ByName("env") != nil {
					if got := call(read, "demo", "prod"); got != codes.PermissionDenied {
						t.Errorf("%s in another environment with a read-only key = %s", method.Name(), got)
					}
				}
				if got := call(app, "demo", "staging"); got == codes.PermissionDenied || got == codes.Unauthenticated {
					t.Errorf("%s with an mk_ key = %s, want it as before", method.Name(), got)
				}
			}
		}
	}
	if called < 25 {
		t.Errorf("%d RPCs called, want all", called)
	}
}

func TestReadOnlyKeyStaysInItsEnvironment(t *testing.T) {
	_, app, read := start(t)
	const doc = `{"flags":{"pay":{"default":"on"}}}`
	flags := mastv1.NewFlagServiceClient(app)
	if _, err := flags.PublishRelease(t.Context(), &mastv1.PublishReleaseRequest{AppId: "demo", Env: "staging", DocumentJson: doc}); err != nil {
		t.Fatal(err)
	}
	if _, err := flags.RollbackRelease(t.Context(), &mastv1.RollbackReleaseRequest{AppId: "demo", Env: "staging", TargetVersion: 1, ExpectedBaseVersion: 9}); err == nil || !strings.Contains(err.Error(), "now v1") {
		t.Errorf("RollbackRelease in place of a release that is not the latest = %v, want a conflict", err)
	}
	flags = mastv1.NewFlagServiceClient(read)
	if r, err := flags.PollRelease(t.Context(), &mastv1.PollReleaseRequest{AppId: "demo", Env: "staging"}); err != nil || r.GetRelease().GetDocumentJson() != doc {
		t.Errorf("PollRelease = %v, %v", r, err)
	}
	evaluate := &mastv1.EvaluateRequest{AppId: "demo", Env: "staging", FlagKey: "pay"}
	if r, err := flags.Evaluate(t.Context(), evaluate); err != nil || r.GetValueJson() != "true" {
		t.Errorf("Evaluate = %v, %v", r, err)
	}
	evaluate.UseDraft = true
	if _, err := flags.Evaluate(t.Context(), evaluate); status.Code(err) != codes.PermissionDenied {
		t.Errorf("Evaluate of the draft = %v, want it refused", err)
	}
	evaluate.UseDraft, evaluate.DocumentJson = false, doc
	if _, err := flags.Evaluate(t.Context(), evaluate); status.Code(err) != codes.PermissionDenied {
		t.Errorf("Evaluate of a document = %v, want it refused", err)
	}
	_, err := flags.KillFlag(t.Context(), &mastv1.KillFlagRequest{AppId: "demo", Env: "staging", FlagKey: "pay", Killed: true})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("KillFlag = %v, want it to say that the key is read-only", err)
	}

	events := mastv1.NewEventServiceClient(read)
	for name, tt := range map[string]struct {
		envs []string
		want codes.Code
	}{
		"its own":             {[]string{"staging", "staging"}, codes.OK},
		"another":             {[]string{"staging", "prod"}, codes.PermissionDenied},
		"none, which is prod": {[]string{""}, codes.PermissionDenied},
	} {
		in := &mastv1.IngestEventsRequest{AppId: "demo"}
		for _, env := range tt.envs {
			in.Events = append(in.Events, &mastv1.EventInput{Name: "viewed", SubjectId: "u", Env: env})
		}
		if r, err := events.IngestEvents(t.Context(), in); status.Code(err) != tt.want || err == nil && r.GetAccepted() != 2 {
			t.Errorf("events of %s environment = %v, %v, want %s", name, r, err, tt.want)
		}
	}
}

// The ID and the source of a platform event are refused at both ways in. The
// name is not to a backend: apps without till's stream report their payments
// themselves.
func TestNoWayInTakesForgedPlatformEvents(t *testing.T) {
	h, app, read := start(t)
	for _, conn := range []*grpc.ClientConn{app, read} {
		r, err := mastv1.NewEventServiceClient(conn).IngestEvents(t.Context(), &mastv1.IngestEventsRequest{AppId: "demo", Events: []*mastv1.EventInput{
			{EventId: "till:evt_1", Name: "till.payment.succeeded", SubjectId: "u", Env: "staging"},
			{Name: "till.payment.succeeded", SubjectId: "u", Source: "platform:till", Env: "staging"},
			{Name: "till.payment.succeeded", SubjectId: "u", Env: "staging"},
		}})
		if err != nil || r.GetAccepted() != 1 || r.GetRejected() != 2 || !strings.Contains(strings.Join(r.GetErrors(), "\n"), "reserved") {
			t.Errorf("IngestEvents = %v, %v", r, err)
		}
	}
	body := `{"events":[{"event_id":"till:evt_1","name":"till.payment.succeeded","anonymous_id":"a"},{"name":"viewed","anonymous_id":"a","source":"platform:till"},{"name":"viewed","anonymous_id":"a"}]}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.EdgeURL+"/v1/edge/apps/demo/events", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if got := do(t, req); !strings.Contains(got, `"accepted":1`) || !strings.Contains(got, `"rejected":2`) || !strings.Contains(got, "reserved") {
		t.Errorf("edge = %s", got)
	}
}

func do(t *testing.T, req *http.Request) string {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return read(t, resp.Body)
}

func read(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
