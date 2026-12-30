package testkit_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/testkit"
	mast "github.com/luminyra/mast/sdk/go"
	"github.com/luminyra/vane"
	"github.com/luminyra/wake"
)

const admin = "/v1/admin/apps"

// must sends a request that has to succeed and reads its answer.
func must(t *testing.T, h *testkit.Harness, method, path, credential, body string) map[string]any {
	t.Helper()
	code, answer := ask(t, h, method, path, credential, body)
	if code != http.StatusOK {
		t.Fatalf("%s %s = %d %s", method, path, code, answer)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(answer), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func refused(t *testing.T, h *testkit.Harness, method, path, credential, body string, code int, want string) {
	t.Helper()
	if got, answer := ask(t, h, method, path, credential, body); got != code || !strings.Contains(answer, want) {
		t.Errorf("%s %s %s = %d %s, want %d %s", method, path, body, got, answer, code, want)
	}
}

// An app is added, gets a key, is turned off and on, and all of it holds at
// once and is in its audit log, without a key or a secret.
func TestSettingUpAnApp(t *testing.T) {
	h, _, _ := start(t)
	who := token(t, h, testkit.ConsoleApp, "u-boss", "mast.settings")
	const flags, publishing = "/v1/apps/new/envs/prod:evaluate", "/v1/apps/new/envs/prod/releases"

	refused(t, h, "POST", admin, who, `{"appId":"not an app"}`, 400, "MAST_INVALID_ARGUMENT")
	must(t, h, "POST", admin, who, `{"appId":"new"}`)
	refused(t, h, "POST", admin, who, `{"appId":"new"}`, 409, "MAST_CONFLICT")
	if me := must(t, h, "GET", "/v1/me", who, ""); me["settings"] != true || me["role"] != "viewer" || !slices.Contains(me["apps"].([]any), any("new")) {
		t.Errorf("me = %v", me)
	}

	refused(t, h, "POST", admin+"/new/keys", who, `{"name":"web","kind":"APP_KEY_KIND_READ"}`, 400, "env")
	refused(t, h, "POST", admin+"/new/keys", who, `{"name":"web","kind":"APP_KEY_KIND_PUBLISH","env":"prod"}`, 400, "env")
	refused(t, h, "POST", admin+"/new/keys", who, `{"name":" ","kind":"APP_KEY_KIND_PUBLISH"}`, 400, "name")
	refused(t, h, "POST", admin+"/new/keys", who, `{"name":"web"}`, 400, "kind")
	refused(t, h, "POST", admin+"/nowhere/keys", who, `{"name":"web","kind":"APP_KEY_KIND_PUBLISH"}`, 404, "MAST_NOT_FOUND")
	read := must(t, h, "POST", admin+"/new/keys", who, `{"name":"web","kind":"APP_KEY_KIND_READ","env":"prod"}`)
	tool := must(t, h, "POST", admin+"/new/keys", who, `{"name":"tool","kind":"APP_KEY_KIND_PUBLISH"}`)
	readKey, toolKey := read["secret"].(string), tool["secret"].(string)
	if !strings.HasPrefix(readKey, "mr_") || !strings.HasPrefix(toolKey, "mk_") || len(readKey) != 35 {
		t.Errorf("made %q and %q", readKey, toolKey)
	}
	must(t, h, "POST", publishing, toolKey, `{"documentJson":"{\"flags\":{\"pay\":{\"default\":\"on\"}}}"}`)
	must(t, h, "POST", flags, readKey, `{"flagKey":"pay"}`)
	refused(t, h, "POST", publishing, readKey, `{}`, 403, "MAST_READ_ONLY_KEY")

	// Turned off, it is closed to its keys and users, but not to operators.
	ann, viewer := token(t, h, "new", "u-ann"), token(t, h, testkit.ConsoleApp, "u-1", "viewer")
	const edges = "/v1/edge/apps/new/envs/prod/snapshot"
	must(t, h, "GET", edges, ann, "")
	must(t, h, "POST", admin+"/new:disable", who, `{}`)
	refused(t, h, "POST", flags, readKey, `{"flagKey":"pay"}`, 403, "MAST_APP_DISABLED")
	refused(t, h, "POST", publishing, toolKey, `{}`, 403, "MAST_APP_DISABLED")
	refused(t, h, "POST", "/v1/apps/new/envs/prod:snapshot", ann, `{}`, 403, "MAST_APP_DISABLED")
	refused(t, h, "GET", edges, "", "", 403, "turned off")
	must(t, h, "GET", "/v1/apps/new/envs/prod/draft", viewer, "")
	must(t, h, "POST", publishing, h.OpKey, `{"documentJson":"{\"flags\":{}}","expectedBaseVersion":1}`)
	must(t, h, "POST", admin+"/new:enable", who, `{}`)
	must(t, h, "GET", edges, ann, "")

	id := read["key"].(map[string]any)["keyId"].(string)
	must(t, h, "DELETE", admin+"/new/keys/"+id, who, "")
	refused(t, h, "DELETE", admin+"/new/keys/"+id, who, "", 404, "MAST_NOT_FOUND")
	refused(t, h, "POST", flags, readKey, `{"flagKey":"pay"}`, 401, "MAST_UNAUTHENTICATED")

	h.Store.Used["new"] = true
	refused(t, h, "DELETE", admin+"/new", who, "", 400, "MAST_FAILED_PRECONDITION")
	h.Store.Used["new"] = false
	_, listed := ask(t, h, "GET", admin+"/new/keys", who, "")
	log, err := h.Flags.ListAudit(t.Context(), "new", wake.Query{})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range slices.Backward(log.Events) {
		if actions = append(actions, e.Action); strings.HasPrefix(e.Action, "app.") && e.Actor.ID != "u-boss" {
			t.Errorf("%s is of %s", e.Action, e.Actor.ID)
		}
	}
	all := printed(t, log.Events)
	for _, key := range []string{readKey, toolKey} {
		if strings.Contains(all, key[3:]) || strings.Contains(listed, key[3:]) {
			t.Error("a key is in the audit log or listed")
		}
	}
	if want := []string{"app.created", "app.key.created", "app.key.created", "flag.release.published", "app.disabled", "flag.release.published", "app.enabled", "app.key.revoked"}; !slices.Equal(actions, want) {
		t.Errorf("audited %q, want %q", actions, want)
	}
	must(t, h, "DELETE", admin+"/new", who, "")
	refused(t, h, "GET", edges, ann, "", 404, "unknown app")
}

// A backend that waits for a release is refused soon after its key was
// revoked, and not told that nothing is new.
func TestAWaitingBackendIsRefused(t *testing.T) {
	h, _, _ := start(t)
	made := must(t, h, "POST", admin+"/demo/keys", h.OpKey, `{"name":"web","kind":"APP_KEY_KIND_READ","env":"prod"}`)
	id := made["key"].(map[string]any)["keyId"].(string)
	answer := make(chan int, 1)
	go func() {
		code, _ := ask(t, h, "GET", "/v1/apps/demo/envs/prod/sync?waitSeconds=9", made["secret"].(string), "")
		answer <- code
	}()
	time.Sleep(200 * time.Millisecond)
	must(t, h, "DELETE", admin+"/demo/keys/"+id, h.OpKey, "")
	select {
	case code := <-answer:
		if code != http.StatusUnauthorized {
			t.Errorf("%d, want 401", code)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("still waiting")
	}
}

// A kill switch reaches the backends of an app that is turned off, and nothing
// else does: not the rest of the release, nor another one, nor a flag restored.
// Once the app is on again they get all of it.
func TestKillingWhileTurnedOff(t *testing.T) {
	h, _, _ := start(t)
	key := must(t, h, "POST", admin+"/demo/keys", h.OpKey, `{"name":"web","kind":"APP_KEY_KIND_READ","env":"prod"}`)["secret"].(string)
	publish := func(base int, doc string) {
		t.Helper()
		must(t, h, "POST", "/v1/apps/demo/envs/prod/releases", h.OpKey, fmt.Sprintf(`{"documentJson":%q,"expectedBaseVersion":%d}`, doc, base))
	}
	kill := func(flag string, killed bool) {
		t.Helper()
		must(t, h, "POST", "/v1/apps/demo/envs/prod/flags/"+flag+":kill", h.OpKey, fmt.Sprintf(`{"killed":%v}`, killed))
	}
	publish(0, `{"flags":{"pay":{"default":"on"},"search":{"default":"on"}}}`)

	client, err := mast.Dial(mast.ClientConfig{Address: h.GRPCAddr, Key: key, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	flags, err := vane.New(vane.Document{}, vane.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(t.TempDir(), "flags.json")
	syncer := mast.NewSyncer(client, flags, mast.SyncConfig{AppID: "demo", CachePath: cache, PollSeconds: 1, Logger: slog.New(slog.DiscardHandler)})
	sync := func(changed bool) {
		t.Helper()
		if got, err := syncer.SyncOnce(t.Context()); err != nil || got != changed {
			t.Fatalf("a poll = %v, %v, want %v", got, err, changed)
		}
	}
	// Both have a fallback that is not what they serve.
	is := func(version int64, pay, search bool) {
		t.Helper()
		if p, s := flags.Bool(t.Context(), "pay", false), flags.Bool(t.Context(), "search", false); p != pay || s != search || syncer.Version() != version {
			t.Errorf("v%d with pay %v and search %v, want v%d with %v and %v", syncer.Version(), p, s, version, pay, search)
		}
	}
	sync(true)
	is(1, true, true)

	must(t, h, "POST", admin+"/demo:disable", h.OpKey, `{}`)
	publish(1, `{"flags":{"pay":{"default":"on"},"search":{"default":"off"},"new":{"default":"on"}}}`)
	sync(false)
	is(1, true, true) // Not what was published.

	polled := make(chan bool, 1)
	go func() { changed, err := syncer.SyncOnce(t.Context()); polled <- changed && err == nil }()
	time.Sleep(100 * time.Millisecond)
	kill("pay", true)
	if !<-polled {
		t.Fatal("a backend that waited did not hear of the kill")
	}
	is(1, false, true)
	sync(false) // It is told once.
	kill("new", true)
	sync(false) // It has no such flag, and is told of that once as well.
	kill("pay", false)
	sync(false)
	is(1, false, true) // A restored flag is no kill.

	// Restarted, it has the kill from its cache.
	again, err := vane.New(vane.Document{}, vane.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := mast.NewSyncer(client, again, mast.SyncConfig{AppID: "demo", CachePath: cache}).LoadCache(); err != nil || again.Bool(t.Context(), "pay", false) || !again.Bool(t.Context(), "search", false) {
		t.Errorf("after a restart pay is on, or search off: %v", err)
	}

	// Its key opens nothing else.
	for _, path := range []string{":evaluate", ":snapshot", "/instances:report"} {
		refused(t, h, "POST", "/v1/apps/demo/envs/prod"+path, key, `{"flagKey":"pay"}`, 403, "MAST_APP_DISABLED")
	}
	if code, answer := ask(t, h, "GET", "/v1/apps/demo/envs/prod/sync?waitSeconds=1&takesKills=true", key, ""); code != 200 || strings.Contains(answer, "search") || !strings.Contains(answer, `"appDisabled":true`) || !strings.Contains(answer, `"killedFlags":["new"]`) {
		t.Errorf("the answer has more than what is killed: %d %s", code, answer)
	}
	// One that does not know what that is, is refused, as it would ask again at once.
	refused(t, h, "GET", "/v1/apps/demo/envs/prod/sync?waitSeconds=1", key, "", 403, "MAST_APP_DISABLED")
	must(t, h, "POST", admin+"/demo:enable", h.OpKey, `{}`)
	sync(true)
	is(5, true, false)
}

// Of an app whose events alone are taken, nothing can be published, and its
// users and keys get nothing.
func TestEventsOnly(t *testing.T) {
	h, _, _ := start(t)
	who := token(t, h, testkit.ConsoleApp, "u-boss", "mast.settings", "mast.publisher")
	must(t, h, "POST", admin, who, `{"appId":"ops","eventsOnly":true}`)
	if app := must(t, h, "GET", admin+"/ops", who, ""); app["eventsOnly"] != true {
		t.Errorf("app = %v", app)
	}
	const env = "/v1/apps/ops/envs/prod"
	for _, credential := range []string{who, h.OpKey} {
		refused(t, h, "POST", admin+"/ops/keys", credential, `{"name":"a","kind":"APP_KEY_KIND_PUBLISH"}`, 400, "MAST_FAILED_PRECONDITION")
		refused(t, h, "PUT", admin+"/ops/webhook", credential, `{"enabled":true,"url":"https://hooks.example.com"}`, 400, "MAST_FAILED_PRECONDITION")
		refused(t, h, "PUT", env+"/draft", credential, `{}`, 403, "MAST_EVENTS_ONLY")
		refused(t, h, "POST", env+"/releases", credential, `{"documentJson":"{\"flags\":{}}"}`, 403, "MAST_EVENTS_ONLY")
		refused(t, h, "POST", "/v1/apps/ops/events:ingest", credential, `{}`, 403, "MAST_EVENTS_ONLY")
		must(t, h, "GET", env+"/releases", credential, "")
		must(t, h, "GET", "/v1/apps/ops/events", credential, "")
	}
	user := token(t, h, "ops", "u-ann")
	refused(t, h, "POST", env+":snapshot", user, `{}`, 403, "MAST_EVENTS_ONLY")
	refused(t, h, "GET", "/v1/edge/apps/ops/envs/prod/snapshot", user, "", 403, "platform's events")
	refused(t, h, "POST", "/v1/edge/apps/ops/events", "", `{"events":[]}`, 403, "platform's events")

	// Another app can be limited so once it has no key and no webhook.
	refused(t, h, "POST", admin+"/demo:setEventsOnly", who, `{"eventsOnly":true}`, 400, "revoke")
	must(t, h, "POST", admin+"/other:setEventsOnly", who, `{"eventsOnly":true}`)
	must(t, h, "POST", admin+"/other:setEventsOnly", who, `{"eventsOnly":false}`)
	must(t, h, "POST", admin+"/other/keys", who, `{"name":"a","kind":"APP_KEY_KIND_PUBLISH"}`)
}

// Two keys of one app are told apart in what they did, and the audit log of an
// app outlives it.
func TestWhoDidWhat(t *testing.T) {
	h, _, _ := start(t)
	who, publisher := token(t, h, testkit.ConsoleApp, "u-boss", "mast.settings"), token(t, h, testkit.ConsoleApp, "u-1", "publisher")
	must(t, h, "POST", admin, who, `{"appId":"new"}`)
	for i, name := range []string{"ci", "cron"} {
		key := must(t, h, "POST", admin+"/new/keys", who, `{"name":"`+name+`","kind":"APP_KEY_KIND_PUBLISH"}`)["secret"].(string)
		r := must(t, h, "POST", "/v1/apps/new/envs/prod/releases", key, fmt.Sprintf(`{"documentJson":"{\"flags\":{}}","expectedBaseVersion":%d}`, i))
		if r["publishedBy"] != "key:new/"+name {
			t.Errorf("published by %v", r["publishedBy"])
		}
	}
	refused(t, h, "POST", admin+"/new/keys", who, `{"name":" ci ","kind":"APP_KEY_KIND_PUBLISH"}`, 409, "of this name")
	must(t, h, "DELETE", admin+"/new", who, "")
	if _, gone := ask(t, h, "GET", "/v1/admin/deletedApps", who, ""); !strings.Contains(gone, `"appId":"new"`) || !strings.Contains(gone, `"deletedBy":"u-boss"`) {
		t.Errorf("deleted: %s", gone)
	}
	if _, log := ask(t, h, "GET", "/v1/apps/new/audit", who, ""); !strings.Contains(log, "app.deleted") || !strings.Contains(log, "key:new/cron") {
		t.Errorf("the audit log is %s", log)
	}
	refused(t, h, "GET", "/v1/apps/new/audit", publisher, "", 403, "MAST_FORBIDDEN")
	refused(t, h, "GET", "/v1/apps/new/envs/prod/releases", who, "", 403, "MAST_FORBIDDEN")
	must(t, h, "POST", admin, who, `{"appId":"new"}`)
	if _, gone := ask(t, h, "GET", "/v1/admin/deletedApps", who, ""); strings.Contains(gone, "new") {
		t.Errorf("served again, and deleted: %s", gone)
	}
}

// The signing secret is shown when it is made, and is not taken along to
// another address.
func TestSettingUpAWebhook(t *testing.T) {
	h, _, _ := start(t)
	const hook = admin + "/demo/webhook"
	save := func(url string, revision any, more string) map[string]any {
		t.Helper()
		return must(t, h, "PUT", hook, h.OpKey, `{"enabled":true,"url":"`+url+`","revision":`+text(revision)+more+`}`)
	}
	for _, url := range []string{"", "http://hooks.example.com", "ftp://hooks.example.com", "https://ann:pw@hooks.example.com", "https://hooks.example.com/a b"} {
		refused(t, h, "PUT", hook, h.OpKey, `{"enabled":true,"url":"`+url+`"}`, 400, "MAST_INVALID_ARGUMENT")
	}
	refused(t, h, "PUT", hook, h.OpKey, `{"url":"https://hooks.example.com","eventTypes":["order.*"]}`, 400, "event_types")
	refused(t, h, "POST", hook+":rotateSecret", h.OpKey, `{}`, 404, "no webhook")

	refused(t, h, "PUT", hook, h.OpKey, `{"enabled":true}`, 400, "none to keep")
	const token = "T0/k3y9SECRETk3y9SECRET"
	first := save("https://hooks.example.com/"+token, 0, `,"eventTypes":["flag.*"]`)
	one := first["secret"].(string)
	revision := func(answer map[string]any) any { return answer["webhook"].(map[string]any)["revision"] }
	if !strings.HasPrefix(one, "whsec_") || strings.Contains(text(first["webhook"].(map[string]any)["secretHint"]), one[6:20]) {
		t.Errorf("made %v", first)
	}
	refused(t, h, "PUT", hook, h.OpKey, `{"url":"https://hooks.example.com/in"}`, 409, "MAST_CONFLICT")
	if hint := first["webhook"].(map[string]any)["urlHint"]; hint != "https://hooks.example.com/••••CRET" {
		t.Errorf("the address shows as %v", hint)
	}
	if w, _, _ := h.Store.Webhook(t.Context(), "demo"); strings.Contains(fmt.Sprint(w), "k3y9SECRET") {
		t.Error("the address is stored in the open")
	}

	// Without an address it stays, and so does the secret.
	same := must(t, h, "PUT", hook, h.OpKey, `{"enabled":true,"revision":`+text(revision(first))+`}`)
	if s, _ := same["secret"].(string); s != "" {
		t.Error("another secret for the same address")
	}
	if ep, err := h.Live.Resolve(t.Context(), "demo"); err != nil || len(ep.Secrets) != 1 || ep.Secrets[0].Encode() != one || !strings.HasSuffix(ep.URL, token) || len(ep.Types) != 0 {
		t.Errorf("in use %+v, %v", ep, err)
	}
	refused(t, h, "POST", hook+":rotateSecret", h.OpKey, `{"overlapHours":169}`, 400, "overlap_hours")
	rotated := must(t, h, "POST", hook+":rotateSecret", h.OpKey, `{"overlapHours":24}`)
	if ep, err := h.Live.Resolve(t.Context(), "demo"); err != nil || len(ep.Secrets) != 2 || ep.Secrets[0].Encode() != rotated["secret"] || ep.Secrets[1].Encode() != one {
		t.Errorf("after the rotation %d secrets, %v", len(ep.Secrets), err)
	}
	moved := save("https://other.example.com/in", revision(rotated), "")
	if ep, err := h.Live.Resolve(t.Context(), "demo"); err != nil || len(ep.Secrets) != 1 || ep.Secrets[0].Encode() != moved["secret"] || moved["secret"] == rotated["secret"] {
		t.Errorf("at another address %d secrets, %v", len(ep.Secrets), err)
	}

	// Set up again, it is not at a revision that a page from before could have.
	must(t, h, "DELETE", hook, h.OpKey, "")
	again := save("https://hooks.example.com/in", 0, "")
	for _, old := range []map[string]any{first, same, rotated, moved} {
		if revision(old) == revision(again) {
			t.Error("a revision came again")
		}
		refused(t, h, "PUT", hook, h.OpKey, `{"url":"https://evil.example.com","revision":`+text(revision(old))+`}`, 409, "MAST_CONFLICT")
	}
	_, answer := ask(t, h, "GET", admin, h.OpKey, "")
	log, err := h.Flags.ListAudit(t.Context(), "demo", wake.Query{})
	if err != nil {
		t.Fatal(err)
	}
	audited := printed(t, log.Events)
	for _, secret := range []string{one, rotated["secret"].(string), moved["secret"].(string), again["secret"].(string)} {
		if strings.Contains(answer+audited, secret[6:]) {
			t.Error("a signing secret is listed or audited")
		}
	}
	if strings.Contains(answer+audited, "k3y9SECRET") || strings.Contains(audited, "example.com") {
		t.Error("an address is in the audit log")
	}
}

func printed(t *testing.T, events []wake.Event) string {
	t.Helper()
	b, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func text(v any) string {
	switch v := v.(type) {
	case int:
		return strconv.Itoa(v)
	case string:
		return `"` + v + `"`
	}
	return "null"
}
