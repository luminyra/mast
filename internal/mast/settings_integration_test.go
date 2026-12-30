//go:build integration

package mast

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/internal/application/settings"
	mastsdk "github.com/luminyra/mast/sdk/go"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/vane"
)

// call sends a request to r's HTTP API with key, and returns the answer.
func call(t *testing.T, r *replica, method, path, key, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://"+r.addrs["http"].String()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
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

// done is call for one that has to succeed; it returns the text field that is
// asked for.
func done(t *testing.T, r *replica, method, path, body, field string) string {
	t.Helper()
	code, answer := call(t, r, method, path, "mo_test", body)
	var out map[string]any
	if err := json.Unmarshal([]byte(answer), &out); code != http.StatusOK || err != nil {
		t.Fatalf("%s %s = %d %s", method, path, code, answer)
	}
	s, _ := out[field].(string)
	return s
}

func openDatabase(t *testing.T, url string) *cask.DB {
	t.Helper()
	db, err := cask.Open("pgx", cask.PoolConfig{URL: url}, cask.Config{Dialect: cask.Postgres})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

const operators = "[operators]\nops = \"mo_test\"\n"

// What one replica changes holds at the other within about a second.
func TestSettingsReachEveryReplica(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	one, err := start(t, database, 31, "", operators)
	if err != nil {
		t.Fatal(err)
	}
	two, err := start(t, database, 32, "", operators)
	if err != nil {
		t.Fatal(err)
	}
	done(t, one, "POST", "/v1/admin/apps", `{"appId":"shop"}`, "")
	key := done(t, one, "POST", "/v1/admin/apps/shop/keys", `{"name":"web","kind":"APP_KEY_KIND_READ","env":"prod"}`, "secret")
	const snapshot = "/v1/apps/shop/envs/prod:snapshot"
	reaches := func(what string, want int) {
		t.Helper()
		if code, answer := call(t, one, "POST", snapshot, key, "{}"); code != want {
			t.Errorf("%s: %d %s at the replica that changed it, want %d", what, code, answer, want)
		}
		begin := time.Now()
		eventually(t, what, func() bool { code, _ := call(t, two, "POST", snapshot, key, "{}"); return code == want })
		if took := time.Since(begin); took > 3*time.Second {
			t.Errorf("%s: %s until the other replica had it", what, took)
		}
	}
	reaches("a new app and key", http.StatusOK)
	done(t, one, "POST", "/v1/admin/apps/shop:disable", `{}`, "")
	reaches("an app turned off", http.StatusForbidden)
	done(t, one, "POST", "/v1/admin/apps/shop:enable", `{}`, "")
	reaches("an app turned on", http.StatusOK)
}

// Without the database, keys are still known and the flags are those from
// before, for browsers as well; and all goes on once it is back.
func TestTheDatabaseIsAway(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	way := newRelay(t, database)
	way.open(t)
	u, err := url.Parse(database)
	if err != nil {
		t.Fatal(err)
	}
	u.Host = way.addr
	r, err := start(t, u.String(), 33, shop, operators)
	if err != nil {
		t.Fatal(err)
	}
	done(t, r, "POST", "/v1/apps/shop/envs/prod/releases", `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`, "")
	const edge = "/v1/edge/apps/shop/envs/prod/snapshot"
	flags := func() {
		t.Helper()
		if code, answer := call(t, r, "GET", edge, "", ""); code != http.StatusOK || !strings.Contains(answer, `"pay":{"value":true`) {
			t.Errorf("browsers get %d %s", code, answer)
		}
		if code, answer := call(t, r, "POST", "/v1/apps/shop/envs/prod:evaluate", "mk_test", `{"flagKey":"pay","caller":{"subject":"u"}}`); code != http.StatusOK || !strings.Contains(answer, `"valueJson":"true"`) {
			t.Errorf("the backend gets %d %s", code, answer)
		}
	}
	flags()
	way.cut()
	eventually(t, "the log to tell of it", func() bool { return strings.Contains(r.log.String(), "the settings cannot be read") })
	flags()
	if code, _ := call(t, r, "GET", "/v1/edge/apps/shop/envs/dev/snapshot", "", ""); code < 500 {
		t.Errorf("an environment that is not known = %d, want an error", code)
	}
	if code, _ := call(t, r, "POST", "/v1/apps/shop/envs/prod:evaluate", "mk_wrong", `{"flagKey":"pay"}`); code != http.StatusUnauthorized {
		t.Errorf("a wrong key = %d", code)
	}
	way.open(t)
	eventually(t, "a change to be taken", func() bool {
		code, _ := call(t, r, "POST", "/v1/admin/apps/shop:disable", "mo_test", "{}")
		return code == http.StatusOK
	})
	if code, _ := call(t, r, "GET", edge, "", ""); code != http.StatusForbidden {
		t.Errorf("turned off = %d", code)
	}
}

// An import takes all that a configuration had of the apps, once or not at
// all, and says no secret.
func TestImport(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	db := openDatabase(t, database)
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fresh := write("mast.toml", fmt.Sprintf("[secrets]\nkey = %q\n[database]\nurl = %q\n[ward]\norigin = \"https://ward.example.com\"\n", sealKey, database))
	run := func(old string, args ...string) (string, error) {
		var out strings.Builder
		err := Import(t.Context(), append([]string{write("old.toml", old), "-config", fresh, "-events-only", "blog"}, args...), Options{Log: &out, Lookup: func(string) (string, bool) { return "", false }}, &out)
		if err != nil {
			out.WriteString(err.Error())
		}
		for _, secret := range []string{"AbCdEfGh", "rk_shop", "sk_blog", "MfKQ9r8", "mk_test"} {
			if strings.Contains(out.String(), secret) {
				t.Errorf("the import tells %s: %s", secret, out.String())
			}
		}
		return out.String(), err
	}
	const old = "node_id = 3\nward.secret_keys = { shop = \"rk_shop\", blog = \"sk_blog\" }\n[database]\nurl = \"postgres://elsewhere/mast\"\n" + shop +
		"read_keys.prod = [\"" + readKey1 + "\"]\nwebhook = { url = \"https://hooks.example.com/in\", secret = \"" + testSecret + "\", events = [\"flag.*\"] }\n[[apps]]\nid = \"blog\"\n"

	if out, err := run(old); err == nil || !strings.Contains(out, "this version's tables") {
		t.Errorf("on a database without the tables: %v\n%s", err, out)
	}
	for spoiled, want := range map[string]string{
		strings.ReplaceAll(old, `"blog"`, `"shop"`):                       "apps[1].id: is listed twice",
		strings.ReplaceAll(old, "https://hooks", "http://hooks"):          "apps[0].webhook: url must be",
		strings.ReplaceAll(old, "{ shop =", "{ nowhere ="):                "names an app that is not in apps",
		strings.ReplaceAll(old, "read_keys.prod", "read_keys.Prod"):       "apps[0].read_keys: must be by environment",
		strings.ReplaceAll(old, "keys = [\"mk_test\"]", "keys = [1]"):     "old.toml",
		strings.ReplaceAll(old, "flag.*", "order.*"):                      "matches no event",
		strings.ReplaceAll(old, "\"mk_test\"", "\"mk_test\", \"no\""):     "apps[0].keys[1]",
		"[database]\nurl = \"postgres://elsewhere/mast\"\n":               "nothing to import",
		strings.ReplaceAll(old, testSecret, "whsec_"):                     "apps[0].webhook.secret",
		strings.ReplaceAll(old, "\"mk_test\"", "\"mk_test\",\"mk_test\""): "is used twice",
	} {
		if out, err := run(spoiled, "-yes"); err == nil || !strings.Contains(out, want) {
			t.Errorf("want %q: %v\n%s", want, err, out)
		}
	}
	out, err := run(old, "-yes")
	if err != nil || !strings.Contains(out, "app shop\n  keys        1 to publish; to read: 1 of prod\n  webhook     yes\n  ward key    yes\n  note        1 keys are shorter") ||
		!strings.Contains(out, "app blog\n  keys        0 to publish; to read: none\n  webhook     none\n  ward key    none\n  events only yes\n  note        its key at ward, sk_, is left out") || !strings.Contains(out, "imported 2 apps") {
		t.Fatalf("the import = %v\n%s", err, out)
	}
	for _, again := range []string{old, "[[apps]]\nid = \"new\"\n[[apps]]\nid = \"blog\"\n"} {
		for _, args := range [][]string{nil, {"-yes"}} {
			if out, err := run(again, args...); err == nil || !strings.Contains(out, "already") {
				t.Errorf("a second import = %v\n%s", err, out)
			}
		}
	}
	if n, err := db.Get[int](t.Context(), `SELECT count(*) FROM apps WHERE events_only = (app_id = 'blog') AND (ward_key <> '') = (app_id = 'shop')`); err != nil || n != 2 {
		t.Errorf("%d apps, %v", n, err)
	}

	r, err := start(t, database, 34, "", operators)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"mk_test": 200, readKey1: 200, "mk_other": 401} {
		if code, answer := call(t, r, "POST", "/v1/apps/shop/envs/prod:snapshot", key, "{}"); code != want {
			t.Errorf("a key from before = %d %s, want %d", code, answer, want)
		}
	}
	_, audit := call(t, r, "GET", "/v1/apps/shop/audit", "mo_test", "")
	if !strings.Contains(audit, `"import"`) || strings.Contains(audit, "hooks.example.com") {
		t.Errorf("audited %s", audit)
	}
	// Tests beside this one may log here too, through slog's default.
	if strings.Contains(r.log.String(), "cannot be opened") || !strings.Contains(r.log.String(), "every stored secret is sealed with the current key") {
		t.Errorf("the log says %s", r.log.String())
	}
}

// Changes made at once leave one winner, and a new key for [secrets] takes the
// place of the one before.
func TestSettingsOnPostgres(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	db := openDatabase(t, database)
	r, err := start(t, database, 35, shop, operators)
	if err != nil {
		t.Fatal(err)
	}
	const hook = "/v1/admin/apps/shop/webhook"
	var won, lost int
	var mu sync.Mutex
	var all sync.WaitGroup
	for i := range 6 {
		all.Go(func() {
			code, answer := call(t, r, "PUT", hook, "mo_test", fmt.Sprintf(`{"enabled":true,"url":"https://%d.example.com"}`, i))
			mu.Lock()
			defer mu.Unlock()
			switch code {
			case http.StatusOK:
				won++
			case http.StatusConflict:
				lost++
			default:
				t.Errorf("%d %s", code, answer)
			}
		})
	}
	all.Wait()
	if won != 1 || lost != 5 {
		t.Errorf("%d saves of 6 won and %d lost", won, lost)
	}

	// Whoever can only write to the database gets no secret sent to them.
	if _, err := db.Exec(t.Context(), `UPDATE app_webhooks SET settings = '{"events":"event.ingested"}'; UPDATE settings_revision SET revision = revision + 1`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the change by hand to be refused", func() bool { return strings.Contains(r.log.String(), "the settings of a webhook cannot be used") })
	if _, answer := call(t, r, "GET", "/v1/admin/apps/shop", "mo_test", ""); !strings.Contains(answer, "cannot be opened") {
		t.Errorf("the console is told %s", answer)
	}
	if code, answer := call(t, r, "POST", hook+":rotateSecret", "mo_test", "{}"); code != http.StatusBadRequest {
		t.Errorf("rotating the secret of a webhook changed by hand = %d %s", code, answer)
	}

	// Something is stored of an app that had an event; one without goes.
	if code, answer := call(t, r, "POST", "/v1/apps/shop/events:ingest", "mk_test", `{"events":[{"name":"viewed","subjectId":"u"}]}`); code != http.StatusOK {
		t.Fatal(code, answer)
	}
	if code, answer := call(t, r, "DELETE", "/v1/admin/apps/shop", "mo_test", ""); code != http.StatusBadRequest || !strings.Contains(answer, "turn it off") {
		t.Errorf("deleting an app in use = %d %s", code, answer)
	}
	done(t, r, "POST", "/v1/admin/apps", `{"appId":"spare"}`, "")
	done(t, r, "PUT", "/v1/admin/apps/spare/webhook", `{"enabled":true,"url":"https://spare.example.com"}`, "")
	next := safe.GenerateKey()
	rotated := fmt.Sprintf("[secrets.previous]\n1 = %q\n", sealKey)
	r.stop()
	if err := <-r.done; err != nil {
		t.Fatal(err)
	}
	r.done <- nil // for the cleanup
	r, err = start(t, database, 35, "", operators+rotated, "MAST_SECRETS_KEY="+next, "MAST_SECRETS_KEY_ID=2")
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := db.Get[string](t.Context(), `SELECT secrets FROM app_webhooks WHERE app_id = 'spare'`)
	if err != nil || !strings.HasPrefix(sealed, Scheme+":2:") || !strings.Contains(r.log.String(), "sealed the stored secrets with the current key") {
		t.Errorf("sealed as %.10s, %v", sealed, err)
	}
	done(t, r, "DELETE", "/v1/admin/apps/spare", "", "")
	if n, err := db.Get[int](t.Context(), `SELECT count(*) FROM app_webhooks WHERE app_id = 'spare'`); err != nil || n != 0 {
		t.Errorf("%d webhooks of an app that is gone, %v", n, err)
	}
}

// A webhook set up in the console is signed with the secret that was shown,
// and what waits is dropped when it is turned off.
func TestWebhookDelivery(t *testing.T) {
	t.Parallel()
	got := make(chan error, 8)
	var mu sync.Mutex
	var secret hail.Secret
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got <- hail.Verify(r.Header, body, secret)
	}))
	defer receiver.Close()
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 36, shop, operators+"[webhooks]\nallow_networks = [\"127.0.0.0/8\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	made := done(t, r, "PUT", "/v1/admin/apps/shop/webhook", `{"enabled":true,"url":"`+receiver.URL+`","eventTypes":["flag.release.published"]}`, "secret")
	secret = hail.MustParseSecret(made)
	mu.Unlock()
	release := func(base int) {
		t.Helper()
		done(t, r, "POST", "/v1/apps/shop/envs/prod/releases", fmt.Sprintf(`{"documentJson":"{\"flags\":{}}","expectedBaseVersion":%d}`, base), "")
	}
	release(0)
	select {
	case err := <-got:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing was posted")
	}
	done(t, r, "POST", "/v1/admin/apps/shop:disable", "{}", "")
	release(1)
	select {
	case err := <-got:
		t.Errorf("an app that is turned off got an event: %v", err)
	case <-time.After(2 * time.Second):
	}
	if d := settings.Digest(made); strings.Contains(r.log.String(), made) || strings.Contains(r.log.String(), d) {
		t.Error("the secret is in the log")
	}
}

// A release that the database has and that cannot be read is measured, told in
// the console, and logged as an error, and does not make mast unready: all
// replicas would go, with every other flag.
func TestUnreadableReleaseIsTold(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	db := openDatabase(t, database)
	r, err := start(t, database, 37, shop, operators)
	if err != nil {
		t.Fatal(err)
	}
	done(t, r, "POST", "/v1/apps/shop/envs/prod/releases", `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`, "")
	const edge = "/v1/edge/apps/shop/envs/prod/snapshot"
	metric := func(name string) string {
		_, all := r.internal(t, "/metrics")
		for line := range strings.Lines(all) {
			if strings.HasPrefix(line, name+"{") || strings.HasPrefix(line, name+" ") {
				return line[strings.LastIndexByte(line, ' ')+1:]
			}
		}
		return "absent"
	}
	call(t, r, "GET", edge, "", "")
	if a, b := metric("mast_flags_stale_duration_seconds"), metric("mast_flags_unreadable"); a != "0\n" || b != "0\n" {
		t.Errorf("stale %q, unreadable %q before", a, b)
	}
	if _, err := db.Exec(t.Context(), `INSERT INTO flag_releases (app_id, env, version, document_json, sha256, published_at) VALUES ('shop', 'prod', 2, '{"flags":5}', '', now())`); err != nil {
		t.Fatal(err)
	}
	if code, answer := call(t, r, "GET", edge, "", ""); code != http.StatusOK || !strings.Contains(answer, `"release_version":1`) {
		t.Errorf("browsers get %d %s", code, answer)
	}
	eventually(t, "the metrics", func() bool {
		return metric("mast_flags_unreadable") == "1\n" && metric("mast_flags_stale_duration_seconds") > "0"
	})
	if _, answer := call(t, r, "GET", "/v1/admin/apps/shop", "mo_test", ""); !strings.Contains(strings.ReplaceAll(answer, " ", ""), `"versionInUse":"1","unreadableVersion":"2"`) {
		t.Errorf("the console is told %s", answer)
	}
	if code, _ := r.internal(t, "/readyz"); code != http.StatusOK || !strings.Contains(r.log.String(), "the latest release cannot be read") {
		t.Errorf("ready = %d, and the log %s", code, r.log.String())
	}
	if _, err := db.Exec(t.Context(), `DELETE FROM flag_releases WHERE version = 2`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the metric to end", func() bool { return metric("mast_flags_unreadable") == "0\n" })
}

// oldBackend runs a backend with the SDK v0.1.0 against r, and returns a function
// that says how often it has polled, and which release and value of pay it has.
func oldBackend(t *testing.T, r *replica) func() (int, string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "oldsdk")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", program, ".")
	build.Dir, build.Env = filepath.Join("testdata", "oldsdk"), append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	run := exec.CommandContext(t.Context(), program, r.addrs["grpc"].String(), "mk_test")
	in, err := run.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = run.Wait() })
	lines := bufio.NewScanner(out)
	return func() (int, string) {
		t.Helper()
		if _, err := io.WriteString(in, "\n"); err != nil || !lines.Scan() {
			t.Fatalf("the backend ended: %v, %v", err, lines.Err())
		}
		polls, state, _ := strings.Cut(lines.Text(), " ")
		n, err := strconv.Atoi(polls)
		if err != nil {
			t.Fatal(err)
		}
		return n, state
	}
}

// The first SDK that was released asks again at once when an answer brings
// nothing. It must not get one because of a kill that it does not know how to
// take: not beside an unreadable release, not after its repair, and not while the
// app is off. The next release has the kill for it.
func TestAnOldBackendDoesNotSpin(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	db := openDatabase(t, database)
	r, err := start(t, database, 40, shop, operators)
	if err != nil {
		t.Fatal(err)
	}
	const env = "/v1/apps/shop/envs/prod"
	done(t, r, "POST", env+"/releases", `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"},\"chat\":{\"default\":\"on\"}}}"}`, "")
	ask := oldBackend(t, r)
	becomes := func(want string) {
		t.Helper()
		eventually(t, "the old backend to have "+want, func() bool { _, state := ask(); return state == want })
	}
	calm := func(when, want string) {
		t.Helper()
		time.Sleep(500 * time.Millisecond) // for the poll that waited
		before, _ := ask()
		time.Sleep(4 * time.Second)
		after, state := ask()
		if per := float64(after-before) / 4; per > 1 || state != want {
			t.Errorf("%s: %.1f polls a second, want 1 at most, and %s, want %s", when, per, state, want)
		}
	}
	becomes("v1 true")
	if _, err := db.Exec(t.Context(), `INSERT INTO flag_releases (app_id, env, version, document_json, sha256, published_at) VALUES ('shop', 'prod', 2, '{"flags":{"pay":{"default":"on","type":"color"}}}', '', now())`); err != nil {
		t.Fatal(err)
	}
	done(t, r, "POST", env+"/flags/pay:kill", `{"killed":true}`, "")
	calm("killed beside an unreadable release", "v1 true")
	if _, err := db.Exec(t.Context(), `UPDATE flag_releases SET document_json = '{"flags":{"pay":{"default":"on"},"chat":{"default":"on"}}}' WHERE version = 2`); err != nil {
		t.Fatal(err)
	}
	becomes("v2 false") // who takes the release now gets the kill with it
	done(t, r, "POST", env+"/flags/pay:kill", `{"killed":true}`, "")
	becomes("v3 false")
	done(t, r, "POST", "/v1/admin/apps/shop:disable", "{}", "")
	done(t, r, "POST", env+"/flags/chat:kill", `{"killed":true}`, "")
	calm("killed while the app is off", "v3 false")
	if _, answer := call(t, r, "GET", env+"/instances", "mo_test", ""); !strings.Contains(answer, `"old"`) || !strings.Contains(strings.ReplaceAll(answer, " ", ""), `"takesKills":false`) {
		t.Errorf("instances = %s", answer)
	}
}

// While the latest release cannot be read, a kill at one replica reaches a
// backend with the SDK and browsers at another within seconds, and a rollback
// gets past it with the kill in it.
func TestKillAndRollBackPastAnUnreadableRelease(t *testing.T) {
	t.Parallel()
	database := casktest.URL(t, "MAST_TEST_DATABASE_URL")
	db := openDatabase(t, database)
	one, err := start(t, database, 38, shop, operators)
	if err != nil {
		t.Fatal(err)
	}
	two, err := start(t, database, 39, "", operators)
	if err != nil {
		t.Fatal(err)
	}
	const env = "/v1/apps/shop/envs/prod"
	done(t, one, "POST", env+"/releases", `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"},\"search\":{\"default\":\"on\"},\"chat\":{\"default\":\"on\"}}}"}`, "")

	client, err := mastsdk.Dial(mastsdk.ClientConfig{Address: two.addrs["grpc"].String(), Key: "mk_test", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	flags, err := vane.New(vane.Document{}, vane.Options{})
	if err != nil {
		t.Fatal(err)
	}
	syncer := mastsdk.NewSyncer(client, flags, mastsdk.SyncConfig{AppID: "shop", CachePath: filepath.Join(t.TempDir(), "flags.json"), RetryDelay: 100 * time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	running.Go(func() { _ = syncer.Run(ctx) })
	// Browsers get killed flags not at all, so that they fall back.
	state := func() string {
		_, answer := call(t, two, "GET", "/v1/edge/apps/shop/envs/prod/snapshot", "", "")
		out := fmt.Sprintf("v%d", syncer.Version())
		for _, key := range []string{"pay", "search", "chat"} {
			out += fmt.Sprintf(" %v/%v", flags.Bool(t.Context(), key, false), strings.Contains(answer, `"`+key+`"`))
		}
		return out
	}
	becomes := func(what, want string) {
		t.Helper()
		begin, last := time.Now(), ""
		for last = state(); last != want; last = state() {
			if time.Since(begin) > 8*time.Second {
				t.Fatalf("%s: %s, want %s", what, last, want)
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("%s after %s", what, time.Since(begin).Round(10*time.Millisecond))
	}
	becomes("synced", "v1 true/true true/true true/true")
	// As a later mast would write it: a rule of a kind that is not known here,
	// and a flag that it killed.
	if _, err := db.Exec(t.Context(), `INSERT INTO flag_releases (app_id, env, version, document_json, sha256, published_at)
		VALUES ('shop', 'prod', 2, '{"flags":{"pay":{"default":"on","type":"color"},"search":{"default":"on"},"chat":{"default":"on","killed":true}}}', '', now())`); err != nil {
		t.Fatal(err)
	}
	becomes("what the unreadable release kills", "v1 true/true true/true false/false")
	done(t, one, "POST", env+"/flags/pay:kill", `{"killed":true,"comment":"it burns"}`, "")
	becomes("the kill at the other replica", "v1 false/false true/true false/false")

	for path, body := range map[string]string{
		"/releases":          `{"documentJson":"{\"flags\":{}}","expectedBaseVersion":1}`,
		"/flags/pay:kill":    `{"killed":false}`,
		"/releases:rollback": `{"targetVersion":1}`,
	} {
		if code, answer := call(t, two, "POST", env+path, "mo_test", body); code != http.StatusBadRequest || !strings.Contains(answer, "MAST_FAILED_PRECONDITION") || !strings.Contains(answer, "roll back to v1") {
			t.Errorf("%s = %d %s", path, code, answer)
		}
	}
	if code, list := call(t, two, "GET", env+"/releases", "mo_test", ""); code != http.StatusOK || strings.Count(strings.ReplaceAll(list, " ", ""), `"unreadable":true`) != 1 {
		t.Errorf("releases = %d %s", code, list)
	}
	done(t, two, "POST", env+"/releases:rollback", `{"targetVersion":1,"overUnreadableVersion":2}`, "")
	becomes("rolled back", "v3 false/false true/true false/false")
	if n, err := db.Get[int](t.Context(), `SELECT count(*) FROM flag_kills`); err != nil || n != 0 {
		t.Errorf("%d kills left, %v", n, err)
	}
	_, audit := call(t, one, "GET", "/v1/apps/shop/audit", "mo_test", "")
	if strings.Count(audit, `unreadable_version`) != 2 || !strings.Contains(audit, "it burns") {
		t.Errorf("audited %s", audit)
	}
	done(t, one, "POST", env+"/flags/pay:kill", `{"killed":false}`, "")
	becomes("restored", "v4 true/true true/true false/false")

}
