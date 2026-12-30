package mast_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	mast "github.com/luminyra/mast/sdk/go"
	"github.com/luminyra/vane"
	"google.golang.org/grpc"
)

type fakeFlagServer struct {
	mastv1.UnimplementedFlagServiceServer
	mu       sync.Mutex
	version  int64
	docJSON  string
	reported *mastv1.ReportInstanceRequest
}

func (f *fakeFlagServer) PollRelease(_ context.Context, r *mastv1.PollReleaseRequest) (*mastv1.PollReleaseResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.version > r.GetSinceVersion() {
		return &mastv1.PollReleaseResponse{
			Changed: true,
			Release: &mastv1.Release{
				AppId:        r.GetAppId(),
				Env:          r.GetEnv(),
				Version:      f.version,
				DocumentJson: f.docJSON,
			},
		}, nil
	}
	return &mastv1.PollReleaseResponse{Changed: false}, nil
}

func (f *fakeFlagServer) ReportInstance(_ context.Context, r *mastv1.ReportInstanceRequest) (*mastv1.InstanceStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reported = r
	return &mastv1.InstanceStatus{AppliedVersion: r.GetAppliedVersion()}, nil
}

type fakeEventServer struct {
	mastv1.UnimplementedEventServiceServer
	mu     sync.Mutex
	events []*mastv1.EventInput
}

func (f *fakeEventServer) IngestEvents(_ context.Context, r *mastv1.IngestEventsRequest) (*mastv1.IngestEventsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, r.GetEvents()...)
	return &mastv1.IngestEventsResponse{Accepted: int32(len(r.GetEvents()))}, nil
}

func TestSyncerCacheAndReporterObserve(t *testing.T) {
	lis, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	flagSrv := &fakeFlagServer{
		version: 4,
		docJSON: `{"flags":{"new-ui":{"default":"off","rules":[{"id":"all","serve":"on"}]}}}`,
	}
	evSrv := &fakeEventServer{}
	gs := grpc.NewServer()
	mastv1.RegisterFlagServiceServer(gs, flagSrv)
	mastv1.RegisterEventServiceServer(gs, evSrv)
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	client, err := mast.Dial(mast.ClientConfig{Address: lis.Addr().String(), Key: "mk_test", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	reporter := mast.NewReporter(client, mast.ReporterConfig{
		AppID:         "demo",
		Env:           "prod",
		BatchSize:     10,
		FlushInterval: 50 * time.Millisecond,
	})
	flags, err := vane.New(vane.Document{}, vane.Options{Observe: reporter.Observe})
	if err != nil {
		t.Fatal(err)
	}

	cachePath := filepath.Join(t.TempDir(), "flags.json")
	syncer := mast.NewSyncer(client, flags, mast.SyncConfig{
		AppID:     "demo",
		Env:       "prod",
		Service:   "checkout",
		CachePath: cachePath,
	})
	changed, err := syncer.SyncOnce(context.Background())
	if err != nil || !changed || syncer.Version() != 4 {
		t.Fatalf("SyncOnce = (%v, %v), ver=%d", changed, err, syncer.Version())
	}

	evalCtx := vane.NewContext(context.Background(), vane.Context{Subject: "user-7"})
	if !flags.Bool(evalCtx, "new-ui", false) {
		t.Fatalf("expected new-ui=true after sync")
	}
	if err := reporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if len(evSrv.events) != 1 || evSrv.events[0].GetName() != "$mast.exposure" {
		t.Fatalf("expected 1 $mast.exposure event, got %+v", evSrv.events)
	}

	// Verify offline cache reload on a fresh vane.Flags instance.
	freshFlags, _ := vane.New(vane.Document{}, vane.Options{})
	freshSyncer := mast.NewSyncer(client, freshFlags, mast.SyncConfig{AppID: "demo", Env: "prod", CachePath: cachePath})
	if err := freshSyncer.LoadCache(); err != nil {
		t.Fatalf("LoadCache: %v", err)
	}
	if !freshFlags.Bool(evalCtx, "new-ui", false) {
		t.Fatalf("expected new-ui=true loaded from disk cache")
	}
}

// quietFlags has no release newer than the one an instance runs.
type quietFlags struct {
	mastv1.FlagServiceClient
	reports []*mastv1.ReportInstanceRequest
}

// PollRelease waits as mast does, which ends a call without a deadline of
// its own after 10 seconds.
func (*quietFlags) PollRelease(ctx context.Context, r *mastv1.PollReleaseRequest, _ ...grpc.CallOption) (*mastv1.PollReleaseResponse, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Duration(r.GetWaitSeconds()) * time.Second):
		return &mastv1.PollReleaseResponse{}, nil
	}
}

func (f *quietFlags) ReportInstance(_ context.Context, r *mastv1.ReportInstanceRequest, _ ...grpc.CallOption) (*mastv1.InstanceStatus, error) {
	f.reports = append(f.reports, r)
	return &mastv1.InstanceStatus{}, nil
}

// An instance that no release reaches is still there, and says so.
func TestSyncerReportsWithEveryPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := filepath.Join(t.TempDir(), "flags.json")
		if err := os.WriteFile(cache, []byte(`{"version":7,"document_json":"{\"flags\":{}}"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		flags, err := vane.New(vane.Document{}, vane.Options{})
		if err != nil {
			t.Fatal(err)
		}
		quiet := &quietFlags{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(105*time.Second, cancel) // not a deadline, which the polls would take over
		syncer := mast.NewSyncer(&mast.Client{Flags: quiet}, flags, mast.SyncConfig{AppID: "demo", InstanceID: "a", CachePath: cache})
		if err := syncer.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if len(quiet.reports) < 4 {
			t.Fatalf("%d reports in 105 seconds, want one with each poll of 25", len(quiet.reports))
		}
		if r := quiet.reports[0]; r.GetAppliedVersion() != 7 || r.GetRejectedVersion() != 0 {
			t.Errorf("reported %v, want version 7 of the cache", r)
		}
	})
}

// hastyFlags answers each poll at once that nothing is new.
type hastyFlags struct {
	quietFlags
	waits []int32
}

func (f *hastyFlags) PollRelease(_ context.Context, r *mastv1.PollReleaseRequest, _ ...grpc.CallOption) (*mastv1.PollReleaseResponse, error) {
	f.waits = append(f.waits, r.GetWaitSeconds())
	return &mastv1.PollReleaseResponse{}, nil
}

// A mast that does not wait is asked once a second, not over and over, and a
// wait that makes no sense is the default one.
func TestSyncerDoesNotSpin(t *testing.T) {
	for _, seconds := range []int32{0, -1} {
		synctest.Test(t, func(t *testing.T) {
			flags, err := vane.New(vane.Document{}, vane.Options{})
			if err != nil {
				t.Fatal(err)
			}
			hasty := &hastyFlags{}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			time.AfterFunc(9500*time.Millisecond, cancel)
			syncer := mast.NewSyncer(&mast.Client{Flags: hasty}, flags, mast.SyncConfig{AppID: "demo", InstanceID: "a", PollSeconds: seconds})
			if err := syncer.Run(ctx); err != nil {
				t.Fatal(err)
			}
			if len(hasty.waits) != 10 || hasty.waits[0] != 25 {
				t.Errorf("with PollSeconds %d: %d polls in 9.5 seconds that wait %d, want 10 that wait 25", seconds, len(hasty.waits), hasty.waits[0])
			}
		})
	}
}
