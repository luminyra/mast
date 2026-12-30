//go:build integration

package mast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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
	"github.com/luminyra/ward/sdk/go/leavers"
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
	r, err := start(t, database, 21, shop, fmt.Sprintf(`
[operators]
ops = "mo_test"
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
	// Those of different users come in any order. The first is of a user who is
	// deleted as soon as NATS is there, and may go with them.
	hear := func(names ...string) {
		t.Helper()
		late := time.After(40 * time.Second)
		for len(names) > 0 {
			select {
			case got := <-heard:
				i := slices.Index(names, got)
				if i < 0 && got == "first" {
					continue
				}
				if i < 0 {
					t.Fatalf("heard of %s, want %v", got, names)
				}
				names = slices.Delete(names, i, i+1)
			case <-late:
				t.Fatalf("not told of %v", names)
			}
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
	if _, metrics := r.internal(t, "/metrics"); !strings.Contains(metrics, "mast_archive_objects_unreadable_total") {
		t.Error("no metric of unreadable objects of the archive")
	}
	report("first", "user_01JONE0000")
	eventually(t, "the missing connection in the log", func() bool { return strings.Contains(r.log.String(), "not connected to NATS yet") })
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: wards, Subjects: []string{"ward_" + suffix + ".>"}}); err != nil {
		t.Fatal(err)
	}
	report("second", "user_01JTWO0000")
	deleted("d1", "user_01JONE0000")

	way.open(t)
	r.connected(t, "1")
	hear("second", "ward.user.deleted")
	gone("user_01JONE0000")

	way.cut()
	r.connected(t, "0")
	eventually(t, "the lost connection in the log", func() bool { return strings.Contains(r.log.String(), "disconnected from NATS") })
	report("third", "user_01JSIX0000")
	deleted("d2", "user_01JTWO0000")
	way.open(t)
	r.connected(t, "1")
	gone("user_01JTWO0000")
	hear("third", "ward.user.deleted")
	// It also stops in good time without NATS, which start sees to.
	way.cut()
	r.connected(t, "0")
}

// wardOf answers as ward does about the users of one app, with its key.
func wardOf(t *testing.T, app, key string, users ...string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id, isUser := strings.CutPrefix(r.URL.Path, "/v1/users/")
		_, isMachine := strings.CutPrefix(r.URL.Path, "/v1/machines/")
		switch {
		case r.URL.Path == "/v1/access/key" && r.Header.Get("Authorization") == "Bearer "+key:
			_, _ = fmt.Fprintf(w, `{"appId":%q,"readOnly":true}`, app)
		case r.URL.Path == "/v1/access/key":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/oauth2/revoke" && r.FormValue("client_id") == app && r.FormValue("client_secret") == key:
		case r.URL.Path == "/oauth2/revoke":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
		case !isUser && !isMachine || r.Header.Get("Authorization") != "Bearer "+key:
			w.WriteHeader(http.StatusUnauthorized)
		case slices.Contains(users, id):
			_, _ = io.WriteString(w, `{}`)
		case isMachine:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"details":[{"reason":"MACHINE_NOT_FOUND","domain":"ward.luminyra.dev"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"details":[{"reason":"USER_NOT_FOUND","domain":"ward.luminyra.dev"}]}`)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// The commands for operators work beside a mast that serves. They delete whom
// ward does not have, and tell which rules name a deleted user.
func TestUserCommands(t *testing.T) {
	t.Parallel()
	const (
		here    = "01890000-0000-7000-8000-000000000001"
		gone    = "01890000-0000-7000-8000-000000000002"
		inRule  = "01890000-0000-7000-8000-000000000003"
		nobody  = "01890000-0000-7000-8000-000000000004"
		machine = "machine_01890000-0000-7000-8000-000000000005"
		guest   = "guest-7"
		last    = "01890001-0000-7000-8000-000000000006" // made after all others
	)
	ward := wardOf(t, "shop", "rk_shop", here)
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	r, err := start(t, database, 22,
		"ward.secret_keys = { shop = \"rk_shop\", other = \"rk_shop\" }\n"+shop+"[[apps]]\nid = \"other\"\n[[apps]]\nid = \"bare\"\n",
		fmt.Sprintf("[operators]\nops = \"mo_test\"\n[ward]\norigin = %q\n", ward.URL))
	if err != nil {
		t.Fatal(err)
	}
	events := fmt.Sprintf(`{"events":[{"name":"viewed","subjectId":%q},{"name":"viewed","subjectId":%q},{"name":"viewed","subjectId":%q},{"name":"viewed","subjectId":%q}]}`, here, gone, machine, guest)
	if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", events); status != http.StatusOK {
		t.Fatalf("reporting = %d %s", status, answer)
	}
	if status, answer := post(t, r, "/v1/apps/shop/identities:alias", "mk_test", fmt.Sprintf(`{"subjectId":%q,"anonymousId":"a-1"}`, gone)); status != http.StatusOK {
		t.Fatalf("linking = %d %s", status, answer)
	}
	if status, answer := post(t, r, "/v1/apps/shop/envs/prod/releases", "mo_test",
		fmt.Sprintf(`{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"off\",\"rules\":[{\"id\":\"friends\",\"subjects\":[\"%s\",\"%s\",\"%s\"],\"serve\":\"on\"}]}}}"}`, here, gone, inRule)); status != http.StatusOK {
		t.Fatalf("publishing = %d %s", status, answer)
	}
	args, o := []string{"-config", r.config}, Options{Log: io.Discard, Lookup: func(string) (string, bool) { return "", false }}
	run := func(app string, yes bool, ids ...string) (string, error) {
		var out strings.Builder
		err := EraseUsers(t.Context(), args, o, app, ids, yes, &out)
		return out.String(), err
	}
	status := func(want string) {
		t.Helper()
		var out strings.Builder
		if err := UserStatus(t.Context(), args, o, "shop", &out); err != nil || out.String() != want {
			t.Errorf("status = %q, %v, want %q", out.String(), err, want)
		}
	}
	const has = "who they are in events: 1, and links to anonymous IDs: 1; flag rules that name them, for you to change: 1"
	out, err := run("shop", false)
	if err != nil || !strings.Contains(out, gone+"  deleted at ward, made 2023-06-28 03:15 UTC, would delete "+has+"\n") || !strings.Contains(out, inRule) ||
		strings.Contains(out, here) || strings.Contains(out, machine) || !strings.Contains(out, "2 to delete, 1 still at ward") {
		t.Errorf("looking = %v\n%s", err, out)
	}
	status("no deletion is under way\n")
	if out, err = run("shop", true, nobody, machine, here); err != nil || !strings.Contains(out, "0 deleted, 1 still at ward, 2 without a record") {
		t.Errorf("nobody of ours = %v\n%s", err, out)
	}
	status("no deletion is under way\n")
	if out, err = run("shop", true); err != nil || !strings.Contains(out, gone+"  deleted at ward, made 2023-06-28 03:15 UTC, deleted "+has+"\n") || !strings.Contains(out, "2 deleted, 1 still at ward") {
		t.Errorf("deleting = %v\n%s", err, out)
	}
	rule := "rule \"friends\" of flag \"pay\" in release 1 of prod names the deleted user "
	status("no deletion is under way\n" + rule + gone + "\n" + rule + inRule + "\n")
	// What cannot be read is said not to have been checked.
	db := openDatabase(t, database)
	if _, err := db.Exec(t.Context(), `INSERT INTO flag_releases (app_id, env, version, document_json, sha256, published_at) VALUES ('shop', 'prod', 7, '{"flags":5}', '', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO flag_drafts (app_id, env, document_json, base_version, revision, updated_at) VALUES ('shop', 'dev', '{"flags":5}', 0, 1, now())`); err != nil {
		t.Fatal(err)
	}
	const unread = " cannot be read by this mast: whether its flag rules name a user was not checked\n"
	status("no deletion is under way\n" + rule + gone + "\n" + rule + inRule + "\nthe draft of dev" + unread + "release 7 of prod" + unread)
	if out, err := run("shop", false); err != nil || !strings.Contains(out, "release 7 of prod"+unread) {
		t.Errorf("looking = %v\n%s", err, out)
	}
	if _, err := db.Exec(t.Context(), `DELETE FROM flag_releases WHERE version = 7`); err != nil {
		t.Fatal(err)
	}
	if out, err = run("shop", true); err != nil || strings.Contains(out, gone) || !strings.Contains(out, "0 deleted, 1 still at ward") {
		t.Errorf("a second time = %v\n%s", err, out)
	}
	// Who is named is gone through again, though only another is still there.
	if out, err = run("shop", true, gone); err != nil || !strings.Contains(out, "1 deleted, 0 still at ward") {
		t.Errorf("again, by name = %v\n%s", err, out)
	}
	if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", events); status != http.StatusOK || !strings.Contains(answer, `"accepted":3`) || !strings.Contains(answer, `"rejected":1`) {
		t.Errorf("reporting after the deletion = %d %s", status, answer)
	}

	// A ward on old data does not know its newest users.
	if status, answer := post(t, r, "/v1/apps/shop/events:ingest", "mk_test", fmt.Sprintf(`{"events":[{"name":"viewed","subjectId":%q}]}`, last)); status != http.StatusOK {
		t.Fatalf("reporting = %d %s", status, answer)
	}
	if out, err = run("shop", true); !errors.Is(err, leavers.ErrOldWard) || !strings.Contains(out, last+"  deleted at ward, made ") || !strings.Contains(out, "after everyone whom ward has, would delete") {
		t.Errorf("one made after all whom ward has = %v\n%s", err, out)
	}
	if out, err = run("shop", true, last); err != nil || !strings.Contains(out, "1 deleted") {
		t.Errorf("the same by name = %v\n%s", err, out)
	}

	if out, err = run("other", true); !errors.Is(err, leavers.ErrKey) {
		t.Errorf("with the key of another app = %v\n%s", err, out)
	}
	for _, app := range []string{"bare", "blog"} { // without a key, and unknown
		if out, err = run(app, true); err == nil || !strings.Contains(err.Error(), app) {
			t.Errorf("app %s = %v\n%s", app, err, out)
		}
	}
	if err := UserStatus(t.Context(), []string{"-config", emptyDatabase(t)}, o, "shop", io.Discard); err == nil || !strings.Contains(err.Error(), "has not started") {
		t.Errorf("a database without tables = %v", err)
	}
}

// emptyDatabase returns the configuration of a mast that never ran.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/mast.toml"
	if err := os.WriteFile(path, fmt.Appendf(nil, "[secrets]\nkey = %q\n[database]\nurl = %q\n", sealKey, casktest.URL(t, "MAST_TEST_DATABASE_URL")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
