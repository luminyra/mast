//go:build integration

package mast

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/mast/event"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/silo"
	till "github.com/luminyra/till/event"
	"github.com/nats-io/nats.go/jetstream"
)

// A payment goes all the way: till tells of it on NATS, mast takes it once,
// tells of it on its own stream and moves it to the bucket when it is old.
func TestPlatformEventsToStreamAndBucket(t *testing.T) {
	t.Parallel()
	ctx, js := t.Context(), testJetStream(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	tills, masts := "TILL_"+suffix, "MAST_"+suffix
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: tills, Subjects: []string{"till_" + suffix + ".>"}, Duplicates: 100 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = js.DeleteStream(context.Background(), tills)
		_ = js.DeleteStream(context.Background(), masts)
	})
	bucket := silo.Config{
		Endpoint: os.Getenv("MAST_TEST_S3_ENDPOINT"), Bucket: "mast", AccessKeyID: "mast-test", SecretAccessKey: "mast-test-secret", PathStyle: true,
	}

	mast, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 1, fmt.Sprintf(`
[operators]
ops = "mo_test"
[[apps]]
id = "shop"
keys = ["mk_test"]
[nats]
url = %q
[events]
enabled = true
stream = %q
subject_prefix = "mast_%s"
interval = "100ms"
[[platform]]
name = "till"
stream = %q
subject_prefix = "till_%s"
[rollup]
every = "1s"
day_every = "1s"
[archive]
enabled = true
prefix = "%s/"
every = "1s"
hot_max_age = "24h"
[archive.silo]
endpoint = %q
bucket = %q
access_key_id = %q
secret_access_key = %q
path_style = true
`, os.Getenv("MAST_TEST_NATS_URL"), masts, suffix, tills, suffix, suffix, bucket.Endpoint, bucket.Bucket, bucket.AccessKeyID, bucket.SecretAccessKey))
	if err != nil {
		t.Fatal(err)
	}

	// till may send an event twice, and later than its stream looks for that.
	paid := time.Now().UTC().Add(-72 * time.Hour).Truncate(time.Millisecond)
	body, err := json.Marshal(till.Message[till.PaymentData]{Type: till.PaymentSucceeded, Timestamp: paid, Data: till.PaymentData{AppID: "shop", UserID: "u1",
		Payment: till.Payment{ID: "pay_1", CustomerID: "u1", Purpose: "order", Amount: 4999, Currency: "usd", Status: "succeeded"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// The app cannot take the payment's ID before it comes.
	forged := `{"events":[{"event_id":"till:evt_1","name":"till.payment.succeeded","anonymous_id":"mallory","value":1}]}`
	for _, path := range []string{"/v1/edge/apps/shop/events", "/v1/apps/shop/events:ingest"} {
		if status, answer := post(t, mast, path, "mk_test", forged); status >= 300 || !strings.Contains(answer, `"rejected":1`) || !strings.Contains(answer, "reserved") {
			t.Errorf("a forged payment at %s = %d %s, want it rejected", path, status, answer)
		}
	}
	pub := dovenats.NewPublisher(js)
	for range 2 {
		if err := pub.Publish(ctx, dove.Message{ID: "evt_1", Topic: "till_" + suffix + ".shop.payment.succeeded", Payload: body}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+mast.addrs["http"].String()+"/v1/apps/shop/envs/prod/releases",
		strings.NewReader(`{"comment":"first","document_json":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer mo_test")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("publishing a release = %s", resp.Status)
	}

	// Both reach mast's stream, on the subjects of their types.
	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: masts}, dovenats.Subscription{Topic: "mast_" + suffix + ".>", Group: "test"}, dovenats.SubscriberOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan dove.Message, 8)
	consumer := dove.NewConsumer(src, func(_ context.Context, m dove.Message) error { got <- m; return nil }, dove.ConsumerConfig{})
	if err := consumer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Close() })
	told := map[event.Type]dove.Message{}
	for len(told) < 2 {
		select {
		case m := <-got:
			typ, err := event.TypeOf(m.Payload)
			if err != nil || told[typ].ID != "" {
				t.Fatalf("message %s of type %q again, or %v", m.ID, typ, err)
			}
			if want := event.Subject("mast_"+suffix, "shop", typ); m.Topic != want {
				t.Errorf("%s is on %s, want %s", typ, m.Topic, want)
			}
			told[typ] = m
		case <-time.After(30 * time.Second):
			t.Fatalf("mast told of %v alone", told)
		}
	}
	released, err := event.Decode[event.ReleasePublishedData](told[event.ReleasePublished].ID, told[event.ReleasePublished].Payload)
	if err != nil || released.Data.Version != 1 || released.Data.Comment != "first" {
		t.Errorf("release = %+v, %v", released, err)
	}
	ingested, err := event.Decode[event.EventIngestedData](told[event.EventIngested].ID, told[event.EventIngested].Payload)
	if d := ingested.Data; err != nil || d.Name != "till.payment.succeeded" || d.SubjectID != "u1" || d.Value == nil || *d.Value != 4999 || !d.OccurredAt.Equal(paid) {
		t.Errorf("payment = %+v, %v", ingested, err)
	}

	// The payment is three days old, so it goes to the bucket.
	client, err := silo.New(bucket)
	if err != nil {
		t.Fatal(err)
	}
	prefix := suffix + "/events/shop/dt=" + paid.Format(time.DateOnly) + "/"
	var keys []string
	for deadline := time.Now().Add(30 * time.Second); len(keys) == 0; time.Sleep(200 * time.Millisecond) {
		for info, err := range client.List(ctx, silo.ListOptions{Prefix: prefix}) {
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, info.Key)
		}
		if time.Now().After(deadline) {
			t.Fatalf("nothing was archived under %s", prefix)
		}
	}
	obj, err := client.Get(ctx, keys[0], silo.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = obj.Body.Close() }()
	gz, err := gzip.NewReader(obj.Body)
	if err != nil {
		t.Fatal(err)
	}
	var archived []evdomain.Event
	for lines := bufio.NewScanner(gz); lines.Scan(); {
		var ev evdomain.Event
		if err := json.Unmarshal(lines.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		archived = append(archived, ev)
	}
	if len(keys) != 1 || len(archived) != 1 || archived[0].EventID != "till:evt_1" || archived[0].Source != "platform:till" || archived[0].Properties["payment_id"] != "pay_1" {
		t.Errorf("archived %+v in %v, want the payment once", archived, keys)
	}
}
