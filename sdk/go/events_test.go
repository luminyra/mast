package mast_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/mast/event"
	mast "github.com/luminyra/mast/sdk/go"
)

// The functions that a webhook calls take the events of NATS too.
func TestDove(t *testing.T) {
	var got []string
	fail := errors.New("database is down")
	h := mast.Events{
		FlagKilled: func(_ context.Context, m event.Message[event.FlagKilledData]) error {
			got = append(got, m.ID+" "+m.Data.FlagKey)
			if m.Data.FlagKey == "bad" {
				return fail
			}
			return nil
		},
	}.Dove()
	killed := func(id, key string) dove.Message {
		return dove.Message{ID: id, Payload: []byte(`{"type":"flag.killed","timestamp":"2026-12-23T00:00:00Z","data":{"appId":"shop","flagKey":"` + key + `"}}`)}
	}
	for name, tt := range map[string]struct {
		msg  dove.Message
		want error
	}{
		"handled":               {msg: killed("m1", "pay")},
		"failed":                {msg: killed("m2", "bad"), want: fail},
		"a type nobody handles": {msg: dove.Message{ID: "m3", Payload: []byte(`{"type":"event.ingested","data":{}}`)}},
		"a type of the future":  {msg: dove.Message{ID: "m4", Payload: []byte(`{"type":"flag.retired","data":{}}`)}},
		"not an event":          {msg: dove.Message{ID: "m5", Payload: []byte(`oops`)}, want: event.ErrMalformed},
	} {
		if err := h(t.Context(), tt.msg); !errors.Is(err, tt.want) {
			t.Errorf("%s = %v, want %v", name, err, tt.want)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"m1 pay", "m2 bad"}) {
		t.Errorf("handled %q", got)
	}
}

// A consumer steps over a body that no retry would read.
func TestNewConsumer(t *testing.T) {
	broker := dove.NewMemory()
	t.Cleanup(func() { _ = broker.Close() })
	topic := event.Subject("", "shop", event.ReleasePublished)
	src, err := broker.Subscribe(topic, "test")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	c := mast.NewConsumer(src, mast.Events{ReleasePublished: func(_ context.Context, m event.Message[event.ReleasePublishedData]) error {
		got <- m.ID
		return nil
	}}, dove.ConsumerConfig{Logger: slog.New(slog.DiscardHandler)})
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := broker.Publish(t.Context(),
		dove.Message{ID: "odd", Topic: topic, Payload: []byte(`oops`)},
		dove.Message{ID: "m1", Topic: topic, Payload: []byte(`{"type":"flag.release.published","data":{"appId":"shop","version":2}}`)},
	); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-got:
		if id != "m1" {
			t.Errorf("got %s", id)
		}
	case <-time.After(10 * time.Second):
		t.Error("nothing came")
	}
}

func TestSubjects(t *testing.T) {
	for _, tt := range []struct{ prefix, app, want string }{
		{"", "shop", "mast.events.shop.>"}, {"", "", "mast.events.>"}, {"eu.mast", "shop", "eu.mast.shop.>"},
	} {
		if got := mast.Subjects(tt.prefix, tt.app); got != tt.want {
			t.Errorf("Subjects(%q, %q) = %q, want %q", tt.prefix, tt.app, got, tt.want)
		}
	}
}
