//go:build integration

package mast

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func testJetStream(t *testing.T) jetstream.JetStream {
	t.Helper()
	nc, err := natsgo.Connect(os.Getenv("MAST_TEST_NATS_URL"))
	if err != nil {
		t.Fatalf("MAST_TEST_NATS_URL: %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

// A stream deleted while mast runs is made again as mast configures it, by
// the publication after the one that finds it gone.
func TestEventsOutliveTheStream(t *testing.T) {
	js := testJetStream(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	cfg := EventsConfig{Stream: "MAST_" + suffix, SubjectPrefix: "mast_" + suffix, MaxAge: time.Hour}
	t.Cleanup(func() { _ = js.DeleteStream(context.Background(), cfg.Stream) })
	p := dovenats.NewStreamPublisher(js, eventStream(cfg))
	m := dove.Message{ID: "e1", Topic: cfg.SubjectPrefix + ".shop.flag.killed", Payload: []byte("{}")}
	if err := p.Publish(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := js.DeleteStream(t.Context(), cfg.Stream); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(t.Context(), m); err == nil {
		t.Fatal("published to a stream that is gone")
	}
	if err := p.Publish(t.Context(), m); err != nil {
		t.Fatalf("the stream did not come back: %v", err)
	}
	s, err := js.Stream(t.Context(), cfg.Stream)
	if err != nil {
		t.Fatal(err)
	}
	info := s.CachedInfo()
	if info.State.Msgs != 1 || info.Config.MaxAge != time.Hour || info.Config.Duplicates != 2*time.Minute || info.Config.Storage != jetstream.FileStorage {
		t.Errorf("the new stream = %+v with %d messages", info.Config, info.State.Msgs)
	}
}
