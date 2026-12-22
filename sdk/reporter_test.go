package mast_test

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	mast "github.com/luminyra/mast/sdk"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/vane"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// ingester is an EventServiceClient that keeps what it is sent. answer
// decides on the nth call, from 1; its events arrive even when it fails, as
// when only the reply is lost.
type ingester struct {
	mastv1.EventServiceClient
	mu     sync.Mutex
	calls  [][]*mastv1.EventInput
	answer func(call int) error
}

func (i *ingester) IngestEvents(_ context.Context, r *mastv1.IngestEventsRequest, _ ...grpc.CallOption) (*mastv1.IngestEventsResponse, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.calls = append(i.calls, r.GetEvents())
	if i.answer != nil {
		if err := i.answer(len(i.calls)); err != nil {
			return nil, err
		}
	}
	return &mastv1.IngestEventsResponse{}, nil
}

func (i *ingester) ids(call int) []string {
	var out []string
	for _, e := range i.calls[call] {
		out = append(out, e.GetEventId())
	}
	return out
}

func reporter(i *ingester, cfg mast.ReporterConfig) *mast.Reporter {
	cfg.AppID = "shop"
	return mast.NewReporter(&mast.Client{Events: i}, cfg)
}

// An event stays until mast has it, under the ID it was given when tracked,
// so that sending it again counts it once.
func TestReporterSendsAgainUnderTheSameID(t *testing.T) {
	i := &ingester{answer: func(call int) error {
		if call == 1 {
			return status.Error(codes.Unavailable, "connection reset")
		}
		return nil
	}}
	r := reporter(i, mast.ReporterConfig{})
	r.Track(mast.TrackEvent{Name: "viewed", SubjectID: "u1"})
	r.Track(mast.TrackEvent{Name: "viewed", SubjectID: "u2", EventID: "mine"})
	if err := r.Flush(t.Context()); err == nil {
		t.Fatal("Flush hides the failure")
	}
	if err := r.Flush(t.Context()); err != nil || len(i.calls) != 2 {
		t.Fatalf("Flush = %v after %d calls, want the events sent again", err, len(i.calls))
	}
	first, again := i.ids(0), i.ids(1)
	if !slices.Equal(first, again) || first[0] == "" || first[1] != "mine" {
		t.Errorf("sent %q, then %q", first, again)
	}
	if err := r.Flush(t.Context()); err != nil || len(i.calls) != 2 {
		t.Errorf("Flush = %v, sent again what mast has", err)
	}
}

// Events that mast will never take do not hold up those behind them.
func TestReporterDropsWhatIsRefused(t *testing.T) {
	i := &ingester{answer: func(call int) error {
		if call == 1 {
			return status.Error(codes.InvalidArgument, "no")
		}
		return nil
	}}
	r := reporter(i, mast.ReporterConfig{BatchSize: 2})
	for n := range 3 {
		r.Track(mast.TrackEvent{Name: "viewed", EventID: fmt.Sprint(n)})
	}
	if err := r.Flush(t.Context()); err != nil || len(i.calls) != 2 || r.Dropped() != 2 {
		t.Errorf("Flush = %v, %d calls, %d dropped", err, len(i.calls), r.Dropped())
	}
	r.Track(mast.TrackEvent{Name: "viewed", Properties: map[string]any{"blob": strings.Repeat("x", 2<<20)}})
	if r.Dropped() != 3 {
		t.Errorf("%d dropped, want the oversized event too", r.Dropped())
	}
}

func TestReporterBoundsItsBufferAndBatches(t *testing.T) {
	i := &ingester{}
	r := reporter(i, mast.ReporterConfig{BatchSize: 10_000, MaxBuffer: 1200})
	for n := range 1300 {
		r.Track(mast.TrackEvent{Name: "viewed", EventID: fmt.Sprint(n)})
	}
	if err := r.Flush(t.Context()); err != nil || r.Dropped() != 100 {
		t.Errorf("Flush = %v, %d dropped, want 100", err, r.Dropped())
	}
	var sizes []int
	for _, c := range i.calls {
		sizes = append(sizes, len(c))
	}
	if !slices.Equal(sizes, []int{500, 500, 200}) || i.ids(0)[0] != "0" {
		t.Errorf("batches of %v from %s, want mast's 500 at most and the oldest first", sizes, i.ids(0)[0])
	}

	i = &ingester{}
	r = reporter(i, mast.ReporterConfig{})
	for range 20 {
		r.Track(mast.TrackEvent{Name: "viewed", Properties: map[string]any{"blob": strings.Repeat("x", 1<<19)}})
	}
	if err := r.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, c := range i.calls {
		size := 0
		for _, e := range c {
			size += len(e.GetPropertiesJson())
		}
		if size > 4<<20 {
			t.Errorf("a batch of %d bytes, more than mast reads", size)
		}
	}
}

func TestExposuresAreReportedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := &ingester{}
		r := reporter(i, mast.ReporterConfig{ExposureInterval: time.Hour})
		see := func(user, flag, variant string) {
			r.Observe(vane.NewContext(t.Context(), vane.Context{Subject: user}), vane.Evaluation{Key: flag, Variant: variant})
		}
		count := func() int {
			i.calls = nil
			if err := r.Flush(t.Context()); err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, c := range i.calls {
				n += len(c)
			}
			return n
		}
		for range 100 {
			see("u1", "pay", "a")
			see("u1", "pay", "b")
			see("u1", "nav", "a")
			see("u2", "pay", "a")
		}
		if n := count(); n != 4 {
			t.Errorf("%d exposures, want 4", n)
		}
		time.Sleep(20 * time.Minute)
		see("u1", "pay", "a")
		if n := count(); n != 0 {
			t.Errorf("%d exposures after 20 minutes, want none", n)
		}
		time.Sleep(41 * time.Minute)
		see("u1", "pay", "a")
		if n := count(); n != 1 {
			t.Errorf("%d exposures after an hour, want it again", n)
		}
	})
	// One that found no room is reported by the next evaluation.
	i := &ingester{}
	r := reporter(i, mast.ReporterConfig{MaxBuffer: 1})
	ctx := vane.NewContext(t.Context(), vane.Context{Subject: "u1"})
	r.Track(mast.TrackEvent{Name: "viewed"})
	r.Observe(ctx, vane.Evaluation{Key: "pay", Variant: "a"})
	_ = r.Flush(t.Context())
	r.Observe(ctx, vane.Evaluation{Key: "pay", Variant: "a"})
	_ = r.Flush(t.Context())
	if len(i.calls) != 2 || i.calls[1][0].GetName() != "$mast.exposure" {
		t.Errorf("calls = %v, want the exposure in the second", i.calls)
	}
}

// Properties that JSON has no form for cost the event, and not in silence.
func TestReporterDropsWhatIsNotJSON(t *testing.T) {
	i := &ingester{}
	r := reporter(i, mast.ReporterConfig{Logger: slog.New(slog.DiscardHandler)})
	r.Track(mast.TrackEvent{Name: "viewed", Properties: map[string]any{"score": math.NaN()}})
	if err := r.Flush(t.Context()); err != nil || len(i.calls) != 0 || r.Dropped() != 1 {
		t.Errorf("Flush = %v, sent %v, %d dropped; want the event dropped", err, i.calls, r.Dropped())
	}
}

// While mast is away, a full batch does not make Run try more often.
func TestRunWaitsWhileMastIsAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		i := &ingester{answer: func(int) error { return status.Error(codes.Unavailable, "away") }}
		r := reporter(i, mast.ReporterConfig{BatchSize: 1, FlushInterval: time.Second})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		for range 50 {
			r.Track(mast.TrackEvent{Name: "viewed"})
			time.Sleep(100 * time.Millisecond)
		}
		synctest.Wait()
		if n := len(i.calls); n > 7 {
			t.Errorf("%d attempts in 5 seconds, want one a second", n)
		}
		i.mu.Lock()
		i.answer = nil
		i.calls = nil
		i.mu.Unlock()
		cancel()
		if err := <-done; err != nil || len(i.calls) != 50 {
			t.Errorf("Run = %v, sent %d on the way out, want all 50", err, len(i.calls))
		}
	})
}

// The connection uses TLS unless told otherwise, and the key goes along with
// the caller's own interceptors.
func TestDialUsesTLS(t *testing.T) {
	https := httptest.NewTLSServer(nil)
	defer https.Close()
	lis, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var key []string
	gs := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&https.TLS.Certificates[0])),
		grpc.UnaryInterceptor(func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			md, _ := metadata.FromIncomingContext(ctx)
			key = md.Get("authorization")
			return next(ctx, req)
		}))
	mastv1.RegisterEventServiceServer(gs, &fakeEventServer{})
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	intercepted := false
	client, err := mast.Connect(mast.ClientConfig{Address: lis.Addr().String(), Key: "mk_test"}, rpc.ClientOptions{
		TLS: https.Client().Transport.(*http.Transport).TLSClientConfig,
		UnaryInterceptors: []grpc.UnaryClientInterceptor{func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			intercepted = true
			return invoker(ctx, method, req, reply, cc, opts...)
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	// A user's token in the context does not go along: mast refuses two.
	if _, err := client.Events.IngestEvents(rpc.WithBearer(t.Context(), "user"), &mastv1.IngestEventsRequest{}); err != nil {
		t.Fatal(err)
	}
	if !intercepted || !slices.Equal(key, []string{"Bearer mk_test"}) {
		t.Errorf("intercepted %v, key %q", intercepted, key)
	}
	plain, err := mast.Dial(mast.ClientConfig{Address: lis.Addr().String(), Key: "mk_test"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Close() }()
	if _, err := plain.Events.IngestEvents(t.Context(), &mastv1.IngestEventsRequest{}); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("an unknown certificate = %v", err)
	}
}
