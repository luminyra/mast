package testkit_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/testkit"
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
// revoked, or its app turned off, and not told that nothing is new.
func TestAWaitingBackendIsRefused(t *testing.T) {
	h, _, _ := start(t)
	made := must(t, h, "POST", admin+"/demo/keys", h.OpKey, `{"name":"web","kind":"APP_KEY_KIND_READ","env":"prod"}`)
	id := made["key"].(map[string]any)["keyId"].(string)
	for _, tt := range []struct {
		name   string
		change func()
		code   int
	}{
		{"turned off", func() { must(t, h, "POST", admin+"/demo:disable", h.OpKey, `{}`) }, 403},
		{"revoked", func() { must(t, h, "DELETE", admin+"/demo/keys/"+id, h.OpKey, "") }, 401},
	} {
		must(t, h, "POST", admin+"/demo:enable", h.OpKey, `{}`)
		answer := make(chan int, 1)
		go func() {
			code, _ := ask(t, h, "GET", "/v1/apps/demo/envs/prod/sync?waitSeconds=9", made["secret"].(string), "")
			answer <- code
		}()
		time.Sleep(200 * time.Millisecond)
		tt.change()
		select {
		case code := <-answer:
			if code != tt.code {
				t.Errorf("%s: %d, want %d", tt.name, code, tt.code)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("%s: still waiting", tt.name)
		}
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

	first := save("https://hooks.example.com/in", 0, `,"eventTypes":["flag.*"]`)
	one := first["secret"].(string)
	revision := func(answer map[string]any) any { return answer["webhook"].(map[string]any)["revision"] }
	if !strings.HasPrefix(one, "whsec_") || strings.Contains(text(first["webhook"].(map[string]any)["secretHint"]), one[6:20]) {
		t.Errorf("made %v", first)
	}
	refused(t, h, "PUT", hook, h.OpKey, `{"url":"https://hooks.example.com/in"}`, 409, "MAST_CONFLICT")

	same := save("https://hooks.example.com/in", revision(first), "")
	if s, _ := same["secret"].(string); s != "" {
		t.Error("another secret for the same address")
	}
	if ep, err := h.Live.Resolve(t.Context(), "demo"); err != nil || len(ep.Secrets) != 1 || ep.Secrets[0].Encode() != one || len(ep.Types) != 0 {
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
	if strings.Contains(audited, "example.com") {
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
