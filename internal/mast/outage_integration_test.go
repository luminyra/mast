//go:build integration

package mast

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/mast/event"
	ward "github.com/luminyra/ward/event"
	"github.com/nats-io/nats.go/jetstream"
)

// relay is the way to NATS, which the test can cut.
type relay struct {
	addr, to string

	mu       sync.Mutex
	listener net.Listener
	conns    []net.Conn
}

// newRelay returns a relay to the NATS at rawURL, cut at first.
func newRelay(t *testing.T, rawURL string) *relay {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{addr: l.Addr().String(), to: u.Host}
	_ = l.Close()
	t.Cleanup(r.cut)
	return r
}

func (r *relay) open(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	l, err := new(net.ListenConfig).Listen(ctx, "tcp", r.addr)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.listener = l
	r.mu.Unlock()
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := new(net.Dialer).DialContext(ctx, "tcp", r.to)
			if err != nil {
				_ = in.Close()
				return
			}
			r.mu.Lock()
			r.conns = append(r.conns, in, out)
			r.mu.Unlock()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
		}
	}()
}

func (r *relay) cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.listener != nil {
		_ = r.listener.Close()
	}
	for _, c := range r.conns {
		_ = c.Close()
	}
	r.listener, r.conns = nil, nil
}

// eventually waits until ok says yes.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(40 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// internal returns the status and the body of a page of r's internal
// listener.
func (r *replica) internal(t *testing.T, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.addrs["internal"].String()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// connected waits for the gauge of the NATS connection to be value, with mast
// ready all the while.
func (r *replica) connected(t *testing.T, value string) {
	t.Helper()
	eventually(t, "messaging_client_connected "+value, func() bool {
		if code, body := r.internal(t, "/readyz"); code != http.StatusOK {
			t.Fatalf("not ready: %d %s", code, body)
		}
		_, metrics := r.internal(t, "/metrics")
		return slices.ContainsFunc(strings.Split(metrics, "\n"), func(line string) bool {
			return strings.HasPrefix(line, "messaging_client_connected{") && strings.HasSuffix(line, " "+value)
		})
	})
}

// mast starts without NATS, and serves on when it goes: what it has to tell
// waits, and so does what it has to hear, a deletion among them.
func TestNATSOutages(t *testing.T) {
	t.Parallel()
	ctx, js := t.Context(), testJetStream(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 36)
	wards, masts := "WARD_"+suffix, "MAST_"+suffix
	t.Cleanup(func() {
		_ = js.DeleteStream(context.Background(), wards)
		_ = js.DeleteStream(context.Background(), masts)
	})
	way := newRelay(t, os.Getenv("MAST_TEST_NATS_URL"))
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	r, err := start(t, database, 21, fmt.Sprintf(`
[operators]
ops = "mo_test"
[[apps]]
id = "shop"
keys = ["mk_test"]
[nats]
url = "nats://%s"
[events]
enabled = true
stream = %q
subject_prefix = "mast_%s"
interval = "100ms"
[[platform]]
name = "ward"
stream = %q
subject_prefix = "ward_%s"
`, way.addr, masts, suffix, wards, suffix))
	if err != nil {
		t.Fatal(err)
	}
	db, err := cask.Open("pgx", cask.PoolConfig{URL: database}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	src, err := dovenats.NewSubscriber(dovenats.Config{JS: js, Stream: masts}, dovenats.Subscription{Topic: event.Subjects("mast_"+suffix, "shop"), Group: "test"}, dovenats.SubscriberOptions{})
	if err != nil {
		t.Fatal(err)
	}
	heard := make(chan string, 16)
	consumer := dove.NewConsumer(src, func(_ context.Context, m dove.Message) error {
		e, err := event.Decode[event.EventIngestedData](m.ID, m.Payload)
		heard <- e.Data.Name
		return err
	}, dove.ConsumerConfig{})
	if err := consumer.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = consumer.Close() })
	report := func(name, user string) {
		t.Helper()
		if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", fmt.Sprintf(`{"events":[{"name":%q,"subjectId":%q}]}`, name, user)); status != http.StatusOK || !strings.Contains(answer, `"accepted":1`) {
			t.Fatalf("reporting %s = %d %s", name, status, answer)
		}
	}
	hear := func(want string) {
		t.Helper()
		select {
		case got := <-heard:
			if got != want {
				t.Errorf("heard of %s, want %s", got, want)
			}
		case <-time.After(40 * time.Second):
			t.Fatalf("%s was not told", want)
		}
	}
	pub := dovenats.NewPublisher(js)
	deleted := func(id, user string) {
		t.Helper()
		b, err := json.Marshal(ward.Message[ward.UserData]{Type: ward.UserDeleted, Timestamp: time.Now(), Data: ward.UserData{AppID: "shop", User: ward.User{UserID: user}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := pub.Publish(ctx, dove.Message{ID: id, Topic: "ward_" + suffix + ".shop.user.deleted", Payload: b}); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(user string) {
		t.Helper()
		eventually(t, user+" to be gone", func() bool {
			n, err := db.Get[int](ctx, `SELECT (SELECT count(*) FROM events WHERE subject_id = @user) + (SELECT count(*) FROM erasures)`, cask.Args{"user": user})
			if err != nil {
				t.Fatal(err)
			}
			return n == 0
		})
		if strings.Contains(r.log.String(), user) {
			t.Errorf("the log names the deleted user %s", user)
		}
	}

	r.connected(t, "0")
	report("first", "user_01JONE0000")
	eventually(t, "the missing connection in the log", func() bool { return strings.Contains(r.log.String(), "not connected to NATS yet") })
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: wards, Subjects: []string{"ward_" + suffix + ".>"}}); err != nil {
		t.Fatal(err)
	}
	report("second", "user_01JTWO0000")
	deleted("d1", "user_01JONE0000")

	way.open(t)
	r.connected(t, "1")
	hear("first")
	hear("second")
	gone("user_01JONE0000")
	hear("ward.user.deleted")

	way.cut()
	r.connected(t, "0")
	eventually(t, "the lost connection in the log", func() bool { return strings.Contains(r.log.String(), "disconnected from NATS") })
	report("third", "user_01JSIX0000")
	deleted("d2", "user_01JTWO0000")
	way.open(t)
	r.connected(t, "1")
	gone("user_01JTWO0000")
	for want := map[string]bool{"third": true, "ward.user.deleted": true}; len(want) > 0; {
		select {
		case got := <-heard:
			if !want[got] {
				t.Errorf("heard of %s", got)
			}
			delete(want, got)
		case <-time.After(40 * time.Second):
			t.Fatalf("not told of %v", want)
		}
	}
	// It also stops in good time without NATS, which start sees to.
	way.cut()
	r.connected(t, "0")
}

// The commands for operators work beside a mast that serves, and tell which
// rules name a deleted user.
func TestUserCommands(t *testing.T) {
	t.Parallel()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 22, "[operators]\nops = \"mo_test\"\n[[apps]]\nid = \"shop\"\nkeys = [\"mk_test\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	const user, other = "user_01JONE0000", "user_01JTWO0000"
	if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", `{"events":[{"name":"viewed","subjectId":"`+user+`"},{"name":"viewed","subjectId":"`+other+`"}]}`); status != http.StatusOK {
		t.Fatalf("reporting = %d %s", status, answer)
	}
	if status, answer := post(t, r, "/v1/apps/shop/envs/prod/releases", "mo_test",
		`{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"off\",\"rules\":[{\"id\":\"friends\",\"subjects\":[\"`+user+`\",\"`+other+`\"],\"serve\":\"on\"}]}}}"}`); status != http.StatusOK {
		t.Fatalf("publishing = %d %s", status, answer)
	}
	args, o := []string{"-config", r.config}, Options{Log: io.Discard, Lookup: func(string) (string, bool) { return "", false }}
	var out strings.Builder
	if err := UserStatus(t.Context(), args, o, "shop", &out); err != nil || out.String() != "no deletion is under way\n" {
		t.Errorf("status = %q, %v", out.String(), err)
	}
	want := "no deletion is under way\nrule \"friends\" of flag \"pay\" in release 1 of prod names the deleted user " + user + "\n"
	for range 2 { // again for one who is gone does no harm
		out.Reset()
		if err := EraseUsers(t.Context(), args, o, "shop", []string{user}, &out); err != nil || out.String() != want {
			t.Errorf("delete = %q, %v, want %q", out.String(), err, want)
		}
	}
	if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", `{"events":[{"name":"viewed","subjectId":"`+user+`"},{"name":"viewed","subjectId":"`+other+`"}]}`); status != http.StatusOK || !strings.Contains(answer, `"accepted":1`) || !strings.Contains(answer, `"rejected":1`) {
		t.Errorf("reporting after the deletion = %d %s", status, answer)
	}
	if err := EraseUsers(t.Context(), args, o, "blog", []string{user}, &out); err == nil || !strings.Contains(err.Error(), "blog") {
		t.Errorf("an app that is not there = %v", err)
	}
	if err := EraseUsers(t.Context(), args, o, "shop", []string{"anon:x"}, &out); err == nil {
		t.Error("an anonymous ID was deleted as a user")
	}
	if err := UserStatus(t.Context(), []string{"-config", emptyDatabase(t)}, o, "shop", &out); err == nil || !strings.Contains(err.Error(), "has not started") {
		t.Errorf("a database without tables = %v", err)
	}
}

// emptyDatabase returns the configuration of a mast that never ran.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/mast.toml"
	if err := os.WriteFile(path, fmt.Appendf(nil, "[database]\nurl = %q\n[[apps]]\nid = \"shop\"\n", casktest.URL(t, "MAST_TEST_DATABASE_URL")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
