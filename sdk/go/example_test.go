package mast_test

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/luminyra/dove"
	"github.com/luminyra/mast/event"
	mast "github.com/luminyra/mast/sdk/go"
)

// The functions are the same for the webhook and for NATS.
func ExampleWebhook() {
	hook, err := mast.Webhook{
		Secrets: []string{os.Getenv("MAST_WEBHOOK_SECRET")},
		FlagKilled: func(_ context.Context, m event.Message[event.FlagKilledData]) error {
			fmt.Println(m.Data.FlagKey, m.Data.Killed)
			return nil
		},
	}.Handler()
	if err != nil {
		log.Print(err)
		return
	}
	mux := http.NewServeMux()
	mux.Handle("POST /webhooks/mast", hook)
}

// A broker in memory stands for NATS, of which dove/nats has the source.
func ExampleNewConsumer() {
	ctx := context.Background()
	broker := dove.NewMemory()
	defer func() { _ = broker.Close() }()
	topic := event.Subject("", "shop", event.FlagKilled)
	src, err := broker.Subscribe(topic, "shop")
	if err != nil {
		log.Print(err)
		return
	}
	done := make(chan struct{})
	consumer := mast.NewConsumer(src, mast.Events{
		FlagKilled: func(_ context.Context, m event.Message[event.FlagKilledData]) error {
			fmt.Println(m.Data.FlagKey, m.Data.Killed)
			close(done)
			return nil
		},
	}, dove.ConsumerConfig{})
	if err := consumer.Start(ctx); err != nil {
		log.Print(err)
		return
	}
	defer func() { _ = consumer.Close() }()
	if err := broker.Publish(ctx, dove.Message{
		ID: "evt_1", Topic: topic,
		Payload: []byte(`{"type":"flag.killed","timestamp":"2026-12-25T08:00:00Z","data":{"appId":"shop","flagKey":"pay","killed":true}}`),
	}); err != nil {
		log.Print(err)
		return
	}
	<-done
	// Output: pay true
}
