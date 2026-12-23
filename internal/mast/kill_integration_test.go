//go:build integration

package mast

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/event"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// A flag killed before a rollback is still killed for the backends that
// sync, in the audit log and in what mast tells of the release.
func TestRollbackTellsOfKilledFlags(t *testing.T) {
	t.Parallel()
	js := testJetStream(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	stream := "KILL_" + suffix
	t.Cleanup(func() { _ = js.DeleteStream(context.Background(), stream) })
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
subject_prefix = "kill_%s"
interval = "100ms"
`, os.Getenv("MAST_TEST_NATS_URL"), stream, suffix))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(mast.addrs["grpc"].String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	flags := mastv1.NewFlagServiceClient(conn)
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer mo_test")

	if _, err := flags.PublishRelease(ctx, &mastv1.PublishReleaseRequest{AppId: "shop", Env: "prod", DocumentJson: `{"flags":{"pay":{"default":"on"}}}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := flags.KillFlag(ctx, &mastv1.KillFlagRequest{AppId: "shop", Env: "prod", FlagKey: "pay", Killed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := flags.RollbackRelease(ctx, &mastv1.RollbackReleaseRequest{AppId: "shop", Env: "prod", TargetVersion: 1}); err != nil {
		t.Fatal(err)
	}

	polled, err := flags.PollRelease(ctx, &mastv1.PollReleaseRequest{AppId: "shop", Env: "prod", SinceVersion: 2})
	if doc := polled.GetRelease().GetDocumentJson(); err != nil || polled.GetRelease().GetVersion() != 3 || doc != `{"flags":{"pay":{"default":"on","killed":true}}}` {
		t.Errorf("a backend gets %s, %v, want v3 with pay killed", doc, err)
	}
	log, err := flags.ListAudit(ctx, &mastv1.ListAuditRequest{AppId: "shop", Action: "flag.release.rollback"})
	if err != nil || len(log.GetEntries()) != 1 {
		t.Fatalf("ListAudit = %v, %v, want the rollback", log, err)
	}
	var attrs struct {
		KilledFlags []string `json:"killed_flags"`
	}
	if err := json.Unmarshal([]byte(log.GetEntries()[0].GetAttrsJson()), &attrs); err != nil || !reflect.DeepEqual(attrs.KilledFlags, []string{"pay"}) {
		t.Errorf("audited %s, %v, want pay as killed", log.GetEntries()[0].GetAttrsJson(), err)
	}

	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: stream}, dovenats.Subscription{Topic: event.Subject("kill_"+suffix, "shop", event.ReleasePublished), Group: "test"}, dovenats.SubscriberOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan dove.Message, 8)
	consumer := dove.NewConsumer(src, func(_ context.Context, m dove.Message) error { got <- m; return nil }, dove.ConsumerConfig{})
	if err := consumer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Close() })
	told := map[int64][]string{}
	for len(told) < 3 {
		select {
		case m := <-got:
			rel, err := event.Decode[event.ReleasePublishedData](m.ID, m.Payload)
			if err != nil {
				t.Fatal(err)
			}
			told[rel.Data.Version] = rel.Data.KilledFlags
		case <-time.After(30 * time.Second):
			t.Fatalf("mast told of %v alone", told)
		}
	}
	if want := map[int64][]string{1: nil, 2: {"pay"}, 3: {"pay"}}; !reflect.DeepEqual(told, want) {
		t.Errorf("flags told of as killed = %v, want %v", told, want)
	}
}
