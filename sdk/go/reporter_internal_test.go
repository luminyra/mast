package mast

import (
	"context"
	"log/slog"
	"testing"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// marshaler fails as a connection does: when the request has no wire form,
// and, once, when mast itself is broken.
type marshaler struct {
	mastv1.EventServiceClient
	broken bool
	got    int
}

func (m *marshaler) IngestEvents(_ context.Context, r *mastv1.IngestEventsRequest, _ ...grpc.CallOption) (*mastv1.IngestEventsResponse, error) {
	if _, err := proto.Marshal(r); err != nil {
		return nil, status.Errorf(codes.Internal, "grpc: error while marshaling: %v", err)
	}
	if m.broken {
		m.broken = false
		return nil, status.Error(codes.Internal, "database is down")
	}
	m.got += len(r.GetEvents())
	return &mastv1.IngestEventsResponse{}, nil
}

// An event that cannot leave this process is dropped rather than tried
// forever. An internal error of mast's has the same code and is tried again.
func TestReporterDropsWhatCannotBeSent(t *testing.T) {
	m := &marshaler{broken: true}
	r := NewReporter(&Client{Events: m}, ReporterConfig{Logger: slog.New(slog.DiscardHandler)})
	for range 20 {
		r.Track(TrackEvent{Name: "viewed"})
	}
	if err := r.Flush(t.Context()); err == nil || r.Dropped() != 0 {
		t.Fatalf("Flush = %v, %d dropped while mast is broken", err, r.Dropped())
	}
	r.buf[7].event.Name = "\xff" // past what Track cleans
	if err := r.Flush(t.Context()); err != nil || m.got != 19 || r.Dropped() != 1 || r.bytes != 0 {
		t.Errorf("Flush = %v, %d sent, %d dropped, %d bytes left; want one dropped", err, m.got, r.Dropped(), r.bytes)
	}
}
