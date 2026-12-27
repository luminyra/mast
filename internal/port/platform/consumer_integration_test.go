//go:build integration

package platform

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	appevents "github.com/luminyra/mast/internal/application/events"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/mast/internal/testkit/static"
	till "github.com/luminyra/till/event"
	ward "github.com/luminyra/ward/event"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type ingestFunc func(app string, ev evdomain.Event) error

func (f ingestFunc) IngestPlatform(_ context.Context, app string, batch []evdomain.Event, _ time.Time) (appevents.IngestResult, error) {
	return appevents.IngestResult{}, f(app, batch[0])
}

func (f ingestFunc) AppDeleted(context.Context, ward.Message[ward.AppData]) error { return nil }

func (f ingestFunc) DeleteUser(context.Context, string, string, evdomain.Event) (bool, error) {
	return false, errors.New("not in this test")
}

// The consumer waits for a stream that is not there yet and for one that was
// deleted, tries an event again that mast failed to take, and steps over
// those that no retry would read or that belong to apps mast does not serve.
func TestConsumerOutlivesStream(t *testing.T) {
	nc, err := natsgo.Connect(os.Getenv("MAST_TEST_NATS_URL"))
	if err != nil {
		t.Fatalf("MAST_TEST_NATS_URL: %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	cfg := SourceConfig{Name: "till", Stream: "TILL_" + suffix, SubjectPrefix: "till_" + suffix, Env: "dev"}
	t.Cleanup(func() { _ = js.DeleteStream(context.Background(), cfg.Stream) })

	got := make(chan evdomain.Event, 8)
	var tries atomic.Int32
	c, err := NewConsumer(js, cfg, ingestFunc(func(app string, ev evdomain.Event) error {
		if tries.Add(1) == 1 {
			return errors.New("the database is away")
		}
		got <- ev
		return nil
	}), static.New("shop"), nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	create := func() {
		t.Helper()
		if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: cfg.Stream, Subjects: []string{cfg.SubjectPrefix + ".>"}}); err != nil {
			t.Fatal(err)
		}
	}
	pub := dovenats.NewPublisher(js)
	pay := func(id, app string) {
		t.Helper()
		b, err := json.Marshal(till.Message[till.PaymentData]{Type: till.PaymentSucceeded, Timestamp: at, Data: till.PaymentData{AppID: app, UserID: "u1", Payment: till.Payment{ID: id, CustomerID: "u1", Amount: 100}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := pub.Publish(t.Context(), dove.Message{ID: id, Topic: cfg.SubjectPrefix + "." + app + ".payment.succeeded", Payload: b}); err != nil {
			t.Fatal(err)
		}
	}
	take := func(id string) {
		t.Helper()
		select {
		case ev := <-got:
			if ev.EventID != "till:"+id || ev.Env != "dev" || ev.AppID != "shop" {
				t.Fatalf("took %+v, want %s", ev, id)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s was not taken", id)
		}
	}

	create()
	pay("other", "blog")
	if err := pub.Publish(t.Context(), dove.Message{ID: "odd", Topic: cfg.SubjectPrefix + ".shop.odd", Payload: []byte("oops")}); err != nil {
		t.Fatal(err)
	}
	pay("p1", "shop")
	take("p1")
	if n := tries.Load(); n != 2 {
		t.Errorf("p1 took %d tries, want 2", n)
	}
	if err := js.DeleteStream(t.Context(), cfg.Stream); err != nil {
		t.Fatal(err)
	}
	create()
	pay("p2", "shop")
	take("p2")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown = %v", err)
	}
}
