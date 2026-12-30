package testkit_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/mast/internal/port/console"
	"github.com/luminyra/mast/internal/port/edge"
	"github.com/luminyra/mast/internal/port/rpc"
	"github.com/luminyra/mast/internal/testkit"
	"github.com/luminyra/seal/pass"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

// whoMay says who may call what, next to operators and the app's mk_ keys,
// which may call all: the console's users from the role on, "key" the
// read-only keys, and "own" every user of the app, about themselves. Two are
// closed to the app's keys: "people" is whoever has a role in mast, and
// "settings" who has that to set up apps, and operators. It is
// written out again here, so that changing who may do what takes two edits,
// and one that is missing here fails.
var whoMay = map[string]string{
	"FlagService/GetDraft":        "viewer",
	"FlagService/DiffDraft":       "viewer",
	"FlagService/PutDraft":        "editor",
	"FlagService/DiscardDraft":    "editor",
	"FlagService/GetRelease":      "viewer",
	"FlagService/ListReleases":    "viewer",
	"FlagService/PublishRelease":  "publisher",
	"FlagService/RollbackRelease": "publisher",
	"FlagService/KillFlag":        "publisher",
	"FlagService/PollRelease":     "viewer key",
	"FlagService/Evaluate":        "viewer key",
	"FlagService/Snapshot":        "viewer key own",
	"FlagService/ReportInstance":  "editor key",
	"FlagService/ListInstances":   "viewer",
	"FlagService/ListAudit":       "viewer",

	"EventService/IngestEvents":      "editor key own",
	"EventService/AliasIdentity":     "editor key own",
	"EventService/ListRecentEvents":  "viewer",
	"EventService/ListIngestErrors":  "viewer",
	"EventService/QueryMetricSeries": "viewer",
	"EventService/ListSchemas":       "viewer",
	"EventService/RegisterSchema":    "editor",
	"EventService/DeleteSchema":      "editor",

	"ExperimentService/GetExperiment":        "viewer",
	"ExperimentService/ListExperiments":      "viewer",
	"ExperimentService/GetExperimentResults": "viewer",
	"ExperimentService/CreateExperiment":     "editor",
	"ExperimentService/StartExperiment":      "publisher",
	"ExperimentService/PauseExperiment":      "publisher",
	"ExperimentService/ConcludeExperiment":   "publisher",

	"AdminService/ListApps":            "people",
	"AdminService/GetApp":              "people",
	"AdminService/ListAppKeys":         "people",
	"AdminService/CreateApp":           "settings",
	"AdminService/EnableApp":           "settings",
	"AdminService/DisableApp":          "settings",
	"AdminService/DeleteApp":           "settings",
	"AdminService/SetEventsOnly":       "settings",
	"AdminService/ListDeletedApps":     "settings",
	"AdminService/SetWardKey":          "settings",
	"AdminService/CreateAppKey":        "settings",
	"AdminService/RevokeAppKey":        "settings",
	"AdminService/SaveWebhook":         "settings",
	"AdminService/RotateWebhookSecret": "settings",
	"AdminService/DeleteWebhook":       "settings",

	"POST /v1/apps/{app_id}/metrics:funnel": "viewer",
	"GET /v1/login":                         "everybody",
	"GET /v1/me":                            "viewer",
	"GET /v1/apps/{app_id}/settings":        "viewer",

	// These treat whoever comes without a token of the app's as nobody known.
	"GET /v1/edge/apps/{app_id}/envs/{env}/snapshot":     "everybody",
	"OPTIONS /v1/edge/apps/{app_id}/envs/{env}/snapshot": "everybody",
	"POST /v1/edge/apps/{app_id}/events":                 "everybody",
	"OPTIONS /v1/edge/apps/{app_id}/events":              "everybody",
}

// sentID is the ID that a browser or an app gave the event stored as id.
func sentID(t *testing.T, id string) string {
	t.Helper()
	parts := strings.SplitN(id, ":", 3)
	if len(parts) != 3 || parts[0] != "client" || len(parts[1]) != 16 {
		t.Errorf("event stored as %q, want client:<sender>:<ID>", id)
		return id
	}
	return parts[2]
}

const rules = `{"flags":{"early":{"default":"off","rules":[{"id":"beta","roles":["beta"],"serve":"on"}]},"pay":{"description":"for the server alone","default":"off","rules":[{"id":"vip","subjects":["u-bob"],"serve":"on"}]},"internal":{"server_only":true,"default":"on"}}}`

func ask(t *testing.T, h *testkit.Harness, method, path, credential, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, h.HTTPURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode, read(t, resp.Body)
}

func token(t *testing.T, h *testkit.Harness, app, user string, roles ...string) string {
	t.Helper()
	s, err := h.Token(app, user, roles...)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func publish(t *testing.T, h *testkit.Harness, env string) {
	t.Helper()
	doc, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := ask(t, h, "POST", "/v1/apps/demo/envs/"+env+"/releases", h.OpKey, `{"documentJson":`+string(doc)+`}`); code != http.StatusOK {
		t.Fatal(code, body)
	}
}

// caller is one who calls everything about the app demo in staging.
type caller struct {
	name, credential string
	role             string // the strongest in mast; "all" may do everything
	key, own         bool
	settings         bool // may set up apps
	people           bool // is no key of an app
}

func (c caller) may(rule string) bool {
	order := []string{"viewer", "editor", "publisher", "all"}
	words := strings.Fields(rule)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "settings":
		return c.settings
	case "people":
		return c.people && c.role != ""
	}
	return rule == "everybody" || slices.Index(order, c.role) >= slices.Index(order, words[0]) ||
		c.key && slices.Contains(words, "key") || c.own && slices.Contains(words, "own")
}

func callers(t *testing.T, h *testkit.Harness) []caller {
	return []caller{
		{name: "an operator", credential: h.OpKey, role: "all", settings: true, people: true},
		{name: "the app's key", credential: h.AppKey, role: "all"},
		{name: "a read-only key", credential: h.ReadKey, key: true},
		{name: "a publisher", credential: token(t, h, testkit.ConsoleApp, "u-1", "publisher"), role: "publisher", people: true},
		{name: "an admin", credential: token(t, h, testkit.ConsoleApp, "u-1", "admin"), role: "publisher", people: true},
		{name: "an editor", credential: token(t, h, testkit.ConsoleApp, "u-1", "viewer", "editor"), role: "editor", people: true},
		{name: "a viewer", credential: token(t, h, testkit.ConsoleApp, "u-1", "viewer"), role: "viewer", people: true},
		{name: "a publisher by mast's own name", credential: token(t, h, testkit.ConsoleApp, "u-1", "till.viewer", "mast.publisher"), role: "publisher", people: true},
		{name: "an editor by mast's own name", credential: token(t, h, testkit.ConsoleApp, "u-1", "mast.editor"), role: "editor", people: true},
		{name: "a viewer by mast's own name", credential: token(t, h, testkit.ConsoleApp, "u-1", "mast.viewer", "quay.publisher"), role: "viewer", people: true},
		{name: "who sets up apps", credential: token(t, h, testkit.ConsoleApp, "u-2", "mast.settings"), role: "viewer", settings: true, people: true},
		{name: "a publisher who sets up apps", credential: token(t, h, testkit.ConsoleApp, "u-2", "mast.settings", "mast.publisher"), role: "publisher", settings: true, people: true},
		{name: "a user whose app has the role to set up apps", credential: token(t, h, "demo", "u-ann", "mast.settings"), own: true},
		{name: "a console user without a role", credential: token(t, h, testkit.ConsoleApp, "u-1", "ward.admin")},
		{name: "a user", credential: token(t, h, "demo", "u-ann"), own: true},
		{name: "a user whose app has such roles too", credential: token(t, h, "demo", "u-ann", "viewer", "editor", "publisher", "admin", "operator", "mast.publisher"), own: true},
		{name: "another app's publisher", credential: token(t, h, "other", "u-ann", "publisher", "admin", "operator")},
		{name: "nobody"},
	}
}

// Every call there is, over gRPC and HTTP, by everybody there is. One that is
// not in whoMay fails, and so does an RPC that rpc.Methods does not have.
func TestWhoMayCallWhat(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "staging") // for PollRelease not to wait
	conn, err := grpc.NewClient(h.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	everybody := callers(t, h)
	seen := map[string]bool{}
	rule := func(name string) string {
		seen[name] = true
		if whoMay[name] == "" {
			t.Errorf("%s is not in whoMay: say who may call it", name)
		}
		return whoMay[name]
	}
	overHTTP := func(c caller, pattern, rule, body string) {
		method, path, _ := strings.Cut(pattern, " ")
		if strings.HasPrefix(path, "/v1/admin/") { // for the app to stay as it is
			path = strings.ReplaceAll(path, "{app_id}", "nowhere")
		}
		path = strings.NewReplacer("{app_id}", "demo", "{env}", "staging", "{version}", "1").Replace(path)
		code, answer := ask(t, h, method, strings.NewReplacer("{", "", "}", "").Replace(path), c.credential, body)
		if refused := code == http.StatusUnauthorized || code == http.StatusForbidden; refused == c.may(rule) {
			t.Errorf("%s by %s = %d %s, want allowed %v", pattern, c.name, code, answer, c.may(rule))
		}
	}

	rpcs := 0
	for _, file := range []protoreflect.FileDescriptor{mastv1.File_mast_v1_flag_proto, mastv1.File_mast_v1_event_proto, mastv1.File_mast_v1_experiment_proto, adminv1.File_mast_admin_v1_admin_proto} {
		for i := range file.Services().Len() {
			service := file.Services().Get(i)
			about := map[bool]string{true: "nowhere", false: "demo"}[service.Name() == "AdminService"]
			for j := range service.Methods().Len() {
				method := service.Methods().Get(j)
				full := "/" + string(service.FullName()) + "/" + string(method.Name())
				if rpc.Methods[full].Role == "" {
					t.Errorf("%s is not in rpc.Methods", full)
				}
				rpcs++
				rule := rule(string(service.Name()) + "/" + string(method.Name()))
				in := dynamicpb.NewMessage(method.Input())
				for name, value := range map[protoreflect.Name]string{"app_id": about, "env": "staging"} {
					if f := method.Input().Fields().ByName(name); f != nil {
						in.Set(f, protoreflect.ValueOf(value))
					}
				}
				for _, c := range everybody {
					ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+c.credential)
					err := conn.Invoke(ctx, full, in, dynamicpb.NewMessage(method.Output()))
					code := status.Code(err)
					if refused := code == codes.PermissionDenied || code == codes.Unauthenticated; refused == c.may(rule) {
						t.Errorf("%s by %s = %v, want allowed %v", full, c.name, err, c.may(rule))
					}
					pattern, body := route(t, method)
					overHTTP(c, pattern, rule, body)
				}
			}
		}
	}
	if rpcs != len(rpc.Methods) {
		t.Errorf("%d RPCs called and %d in rpc.Methods", rpcs, len(rpc.Methods))
	}
	for pattern := range console.Routes {
		for _, c := range everybody {
			overHTTP(c, pattern, rule(pattern), "")
		}
	}
	for pattern := range edge.Routes {
		for _, c := range everybody {
			if c.key || c.role == "all" {
				continue // The edge knows no keys.
			}
			overHTTP(c, pattern, rule(pattern), "{}")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(whoMay)) {
		if !seen[name] {
			t.Errorf("%s is in whoMay, but does not exist", name)
		}
	}
}

// route is the HTTP method and path of an RPC, and a body when it takes one.
func route(t *testing.T, method protoreflect.MethodDescriptor) (pattern, body string) {
	t.Helper()
	rule, _ := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule)
	if rule.GetBody() != "" {
		body = "{}"
	}
	switch p := rule.GetPattern().(type) {
	case *annotations.HttpRule_Get:
		return "GET " + p.Get, body
	case *annotations.HttpRule_Put:
		return "PUT " + p.Put, body
	case *annotations.HttpRule_Post:
		return "POST " + p.Post, body
	case *annotations.HttpRule_Delete:
		return "DELETE " + p.Delete, body
	default:
		t.Fatalf("%s has no HTTP path", method.FullName())
		return "", ""
	}
}

// A user without a role in mast gets what is theirs, and cannot name another.
func TestUsersActForThemselves(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	ann, bob := token(t, h, "demo", "u-ann", "beta"), token(t, h, "demo", "u-bob")
	const snapshot, ingest, alias, edges = "/v1/apps/demo/envs/prod:snapshot", "/v1/apps/demo/events:ingest", "/v1/apps/demo/identities:alias", "/v1/edge/apps/demo/events"
	for _, tt := range []struct {
		name, path, credential, body string
		code                         int
		want                         string
	}{
		{"her flags", snapshot, ann, `{}`, 200, `"valueJson":"false"`},
		{"his flags", snapshot, bob, `{}`, 200, `"valueJson":"true"`},
		{"her flags, by name", snapshot, ann, `{"caller":{"subject":"u-ann","app":"demo","platform":"web","clientVersion":"1.2.3"}}`, 200, `"valueJson":"false"`},
		{"his flags to her", snapshot, ann, `{"caller":{"subject":"u-bob"}}`, 403, "MAST_OTHER_USER"},
		{"another organization's flags", snapshot, ann, `{"caller":{"org":"acme"}}`, 403, "MAST_OTHER_USER"},
		{"another app's flags", snapshot, ann, `{"caller":{"app":"other"}}`, 403, "MAST_OTHER_USER"},
		{"flags of a role", snapshot, ann, `{"caller":{"roles":["staff"]}}`, 403, "MAST_OTHER_USER"},
		{"flags of a role in an organization", snapshot, ann, `{"caller":{"orgRoles":["owner"]}}`, 403, "MAST_OTHER_USER"},
		{"flags of a scope", snapshot, ann, `{"caller":{"scopes":["x"]}}`, 403, "MAST_OTHER_USER"},
		{"flags of an authentication method", snapshot, ann, `{"caller":{"authMethod":"api_key"}}`, 403, "MAST_OTHER_USER"},
		{"flags of an attribute", snapshot, ann, `{"caller":{"attrs":{"plan":"pro"}}}`, 403, "MAST_OTHER_USER"},
		{"events", ingest, ann, `{"events":[{"eventId":"1","name":"viewed"},{"eventId":"2","name":"viewed","subjectId":"u-ann","anonymousId":"a-1"}]}`, 200, `"accepted":2`},
		{"events of another", ingest, ann, `{"events":[{"eventId":"3","name":"viewed"},{"eventId":"4","name":"viewed","subjectId":"u-bob"},{"eventId":"5","name":"viewed","orgId":"acme"}]}`, 200, `"rejected":2`},
		{"events at the edge", edges, ann, `{"events":[{"event_id":"6","name":"viewed"},{"event_id":"7","name":"viewed","subject_id":"u-ann"}]}`, 202, `"accepted":2`},
		{"events of another at the edge", edges, ann, `{"events":[{"event_id":"8","name":"viewed","subject_id":"u-bob"},{"event_id":"9","name":"viewed","org_id":"acme"}]}`, 202, `"rejected":2`},
		{"nobody's events", edges, "", `{"events":[{"event_id":"10","name":"viewed","anonymous_id":"a-2"}]}`, 202, `"accepted":1`},
		{"a user's events from nobody", edges, "", `{"events":[{"event_id":"11","name":"viewed","subject_id":"u-bob","anonymous_id":"a-2"}]}`, 202, `"rejected":1`},
		{"a user's events from another app's", edges, token(t, h, "other", "u-bob"), `{"events":[{"event_id":"12","name":"viewed","subject_id":"u-bob"}]}`, 202, `"rejected":1`},
		{"events with a token that does not hold", edges, "expired", `{"events":[{"event_id":"13","name":"viewed","anonymous_id":"a-2"}]}`, 401, "access token"},
		{"a managed anonymous ID", alias, ann, `{"anonymousId":"beacon_v"}`, 403, "MAST_FORBIDDEN"},
		{"a managed ID with a console role", alias, token(t, h, testkit.ConsoleApp, "u-ann", "editor"), `{"anonymousId":"beacon_v","subjectId":"u-ann"}`, 403, "MAST_FORBIDDEN"},
		{"a managed event from a user", ingest, ann, `{"events":[{"name":"redirect","source":"beacon"}]}`, 403, "MAST_FORBIDDEN"},
		{"a managed event at the edge", edges, "", `{"events":[{"name":"redirect","anonymous_id":"beacon_v"}]}`, 202, `"rejected":1`},
		{"her anonymous ID", alias, ann, `{"anonymousId":"a-3"}`, 200, `"linked":true`},
		{"her anonymous ID again, by name", alias, ann, `{"anonymousId":"a-3","subjectId":"u-ann"}`, 200, `"linked":true`},
		{"an anonymous ID for him", alias, ann, `{"anonymousId":"a-4","subjectId":"u-bob"}`, 403, "MAST_OTHER_USER"},
		{"her anonymous ID for himself", alias, bob, `{"anonymousId":"a-3"}`, 409, "MAST_CONFLICT"},
		{"her anonymous ID for him, by the backend", alias, h.AppKey, `{"anonymousId":"a-3","subjectId":"u-bob"}`, 200, `"linked":true`},
	} {
		code, body := ask(t, h, http.MethodPost, tt.path, tt.credential, tt.body)
		if code != tt.code || !strings.Contains(strings.ReplaceAll(body, " ", ""), strings.ReplaceAll(tt.want, " ", "")) {
			t.Errorf("%s = %d %s, want %d %s", tt.name, code, body, tt.code, tt.want)
		}
		if strings.Contains(body, "vip") || strings.Contains(body, "server alone") || strings.Contains(body, "internal") {
			t.Errorf("%s shows the rules: %s", tt.name, body)
		}
	}

	_, list := ask(t, h, http.MethodGet, "/v1/apps/demo/events?env=prod&limit=100", h.OpKey, "")
	var stored struct {
		Events []struct{ EventID, SubjectID, AnonymousID string }
	}
	if err := json.Unmarshal([]byte(list), &stored); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ev := range stored.Events {
		got[sentID(t, ev.EventID)] = ev.SubjectID
	}
	want := map[string]string{"1": "u-ann", "2": "u-ann", "3": "u-ann", "6": "u-ann", "7": "u-ann", "10": ""}
	if !maps.Equal(got, want) {
		t.Errorf("stored %v, want %v", got, want)
	}
}

// The same user, version and platform have the same flags at both ways in.
func TestSnapshotsAgree(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	for user, want := range map[string]string{"u-ann": "false", "u-bob": "true"} {
		credential := token(t, h, "demo", user)
		_, body := ask(t, h, http.MethodPost, "/v1/apps/demo/envs/prod:snapshot", credential, `{}`)
		// The ID in the address is of nobody signed in, and counts for nothing.
		_, edge := ask(t, h, http.MethodGet, "/v1/edge/apps/demo/envs/prod/snapshot?anonymous_id=u-bob", credential, "")
		var a struct {
			Etag  string
			Flags map[string]struct{ ValueJSON string }
		}
		var b struct {
			Etag  string
			Flags map[string]struct{ Value any }
		}
		if json.Unmarshal([]byte(body), &a) != nil || json.Unmarshal([]byte(edge), &b) != nil || a.Etag == "" || a.Etag != b.Etag ||
			a.Flags["pay"].ValueJSON != want || fmt.Sprint(b.Flags["pay"].Value) != want {
			t.Errorf("%s: %s and at the edge %s", user, body, edge)
		}
	}
}

// edgeFlags are the flags at the edge of whoever has credential and names
// themselves anonymous.
func edgeFlags(t *testing.T, h *testkit.Harness, credential, anonymous string) (int, map[string]any) {
	t.Helper()
	code, body := ask(t, h, http.MethodGet, "/v1/edge/apps/demo/envs/prod/snapshot?anonymous_id="+anonymous, credential, "")
	var out struct {
		Flags map[string]struct{ Value any }
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err)
	}
	flags := map[string]any{}
	for name, f := range out.Flags {
		flags[name] = f.Value
	}
	return code, flags
}

// The roles that ward gave a user in the app are theirs in its flags, at both
// ways in.
func TestRolesReachTheFlags(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	for role, want := range map[string]bool{"beta": true, "alpha": false} {
		credential := token(t, h, "demo", "u-ann", role)
		if code, flags := edgeFlags(t, h, credential, ""); code != http.StatusOK || flags["early"] != want {
			t.Errorf("%s at the edge = %d %v, want early %v", role, code, flags, want)
		}
		_, body := ask(t, h, http.MethodPost, "/v1/apps/demo/envs/prod:snapshot", credential, `{}`)
		var out struct {
			Flags map[string]struct{ ValueJSON string }
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil || out.Flags["early"].ValueJSON != fmt.Sprint(want) {
			t.Errorf("%s = %s, %v, want early %v", role, body, err, want)
		}
	}
}

// mustPost has the whole of body taken.
func mustPost(t *testing.T, h *testkit.Harness, path, credential, body string) {
	t.Helper()
	if code, answer := ask(t, h, http.MethodPost, path, credential, body); code >= 300 || strings.Contains(answer, `"rejected":1`) {
		t.Fatalf("%s = %d %s", path, code, answer)
	}
}

// startExperiment starts one on the flag pay in prod, which counts who bought.
func startExperiment(t *testing.T, h *testkit.Harness) (id string) {
	t.Helper()
	var experiment struct{ ID string }
	if code, body := ask(t, h, http.MethodPost, "/v1/apps/demo/envs/prod/experiments", h.OpKey, `{"name":"x","flagKey":"pay","controlVariant":"off","expectedWeights":[{"variant":"off","weight":50},{"variant":"on","weight":50}],"primaryMetric":{"name":"bought","eventName":"bought","kind":"METRIC_KIND_CONVERSION"}}`); code != http.StatusOK || json.Unmarshal([]byte(body), &experiment) != nil {
		t.Fatal(code, body)
	}
	mustPost(t, h, "/v1/apps/demo/envs/prod/experiments/"+experiment.ID+":start", h.OpKey, `{}`)
	return experiment.ID
}

// results are how many people saw each variant, and how many of them bought.
func results(t *testing.T, h *testkit.Harness, experiment string) map[string]int {
	t.Helper()
	_, body := ask(t, h, http.MethodGet, "/v1/apps/demo/envs/prod/experiments/"+experiment+"/results", h.OpKey, "")
	var out struct {
		Primary struct {
			Variants []struct {
				Variant                string
				Exposures, Conversions json.Number
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatal(err, body)
	}
	got := map[string]int{}
	for _, v := range out.Primary.Variants {
		seen, _ := v.Exposures.Int64()
		sold, _ := v.Conversions.Int64()
		got[v.Variant+" seen"], got[v.Variant+" sold"] = int(seen), int(sold)
	}
	return got
}

// Whoever sends a user's ID as an anonymous one is not that user: not in the
// flags they get, nor in what an experiment counts, before the user linked an
// anonymous ID of their own or after.
func TestAnonymousIsNoUser(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	ann, bob := token(t, h, "demo", "u-ann"), token(t, h, "demo", "u-bob")

	if _, flags := edgeFlags(t, h, bob, ""); flags["pay"] != true {
		t.Errorf("his flags = %v", flags)
	}
	for _, id := range []string{"u-bob", "anon:u-bob", ""} {
		if code, flags := edgeFlags(t, h, "", id); code != http.StatusOK || flags["pay"] != false {
			t.Errorf("flags of nobody as %q = %d %v, want none of his", id, code, flags)
		}
	}
	if code, _ := edgeFlags(t, h, "expired", "a-1"); code != http.StatusUnauthorized {
		t.Errorf("flags with a token that does not hold = %d, want 401", code)
	}

	const edges = "/v1/edge/apps/demo/events"
	experiment := startExperiment(t, h)
	post := func(path, credential, body string) { t.Helper(); mustPost(t, h, path, credential, body) }
	exposure := func(id, variant string) string {
		return `{"events":[{"name":"$mast.exposure","anonymous_id":"` + id + `","properties":{"flag":"pay","variant":"` + variant + `"}}]}`
	}
	// Somebody says first that bob is in the other group, and ann's visit is
	// from before she signs in.
	post(edges, "", exposure("u-bob", "off"))
	post(edges, "", exposure("a-ann", "off"))
	post(edges, bob, exposure("a-bob", "on"))
	post("/v1/apps/demo/identities:alias", ann, `{"anonymousId":"a-ann"}`)
	// Now her anonymous ID is linked, and whoever knows it buys as her.
	post(edges, "", `{"events":[{"event_id":"forged","name":"bought","anonymous_id":"a-ann"}]}`)
	bought := func() map[string]int { t.Helper(); return results(t, h, experiment) }
	// Ann, and nobody as u-bob, saw off; bob saw on.
	if got, want := bought(), map[string]int{"off seen": 2, "off sold": 0, "on seen": 1, "on sold": 0}; !maps.Equal(got, want) {
		t.Errorf("results = %v, want %v", got, want)
	}
	post(edges, ann, `{"events":[{"event_id":"hers","name":"bought","anonymous_id":"a-ann"}]}`)
	post(edges, bob, `{"events":[{"event_id":"his","name":"bought"}]}`)
	if got, want := bought(), map[string]int{"off seen": 2, "off sold": 1, "on seen": 1, "on sold": 1}; !maps.Equal(got, want) {
		t.Errorf("results = %v, want %v once they buy themselves", got, want)
	}
	_, list := ask(t, h, http.MethodGet, "/v1/apps/demo/events?env=prod&name=bought", h.OpKey, "")
	var stored struct {
		Events []struct{ EventID, SubjectID string }
	}
	if err := json.Unmarshal([]byte(list), &stored); err != nil {
		t.Fatal(err)
	}
	for i := range stored.Events {
		stored.Events[i].EventID = sentID(t, stored.Events[i].EventID)
	}
	if want := []struct{ EventID, SubjectID string }{{"his", "u-bob"}, {"hers", "u-ann"}, {"forged", ""}}; !slices.Equal(stored.Events, want) {
		t.Errorf("stored %v, want %v", stored.Events, want)
	}
}

// Bob links his anonymous ID and signs out, and the backend shows the visitor
// the other variant. What it reports of anon:<ID> then is not bob's, who gets
// his own variant when he is back and buys.
func TestLinkedVisitorIsNotTheUser(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	bob := token(t, h, "demo", "u-bob")
	experiment := startExperiment(t, h)
	mustPost(t, h, "/v1/apps/demo/identities:alias", bob, `{"anonymousId":"i"}`)
	mustPost(t, h, "/v1/apps/demo/events:ingest", h.AppKey, `{"events":[{"name":"$mast.exposure","subjectId":"anon:i","propertiesJson":"{\"flag\":\"pay\",\"variant\":\"off\"}"}]}`)
	mustPost(t, h, "/v1/edge/apps/demo/events", bob, `{"events":[{"name":"$mast.exposure","anonymous_id":"i","properties":{"flag":"pay","variant":"on"}},{"name":"bought","anonymous_id":"i"}]}`)
	if got, want := results(t, h, experiment), map[string]int{"on seen": 1, "on sold": 1, "off seen": 1, "off sold": 0}; !maps.Equal(got, want) {
		t.Errorf("results = %v, want %v", got, want)
	}
}

// ward gives nobody an ID that starts as a visitor's does. A token of one
// holds nowhere, or its user would be counted as that visitor.
func TestNoUserIsAVisitor(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	for path, body := range map[string]string{
		"/v1/apps/demo/envs/prod:snapshot": `{}`,
		"/v1/apps/demo/events:ingest":      `{"events":[{"name":"viewed"}]}`,
		"/v1/apps/demo/identities:alias":   `{"anonymousId":"a-1"}`,
		"/v1/edge/apps/demo/events":        `{"events":[{"name":"viewed"}]}`,
	} {
		for user, want := range map[string]int{"anon:a-1": http.StatusUnauthorized, "anon:": http.StatusUnauthorized, "anonymous": http.StatusOK} {
			if code, answer := ask(t, h, http.MethodPost, path, token(t, h, "demo", user), body); code != want && (want != http.StatusOK || code != http.StatusAccepted) {
				t.Errorf("%s by %s = %d %s, want %d", path, user, code, answer, want)
			}
		}
	}
	if code, _ := edgeFlags(t, h, token(t, h, "demo", "anon:a-1"), ""); code != http.StatusUnauthorized {
		t.Errorf("flags at the edge = %d, want 401", code)
	}
}

// What a gateway signed says who the users of an app are, and makes nobody an
// operator: that takes an access token of the console's app, which the gateway
// may send along.
func TestGatewayMakesNoOperator(t *testing.T) {
	h, _, _ := start(t)
	publish(t, h, "prod")
	secret, err := base64.StdEncoding.DecodeString(testkit.GatewaySecret)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	as := func(app, user, credential, method, path, body string, roles ...string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, h.HTTPURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if err := signer.Write(pass.HeaderCarrier(req.Header), pass.Identity{Issuer: "https://auth.example.com", Subject: user, App: app, Roles: roles}); err != nil {
			t.Fatal(err)
		}
		if credential != "" {
			req.Header.Set("Authorization", "Bearer "+credential)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode, read(t, resp.Body)
	}
	const console = testkit.ConsoleApp
	for _, tt := range []struct {
		name, app, credential, method, path, body string
		code                                      int
		want                                      string
	}{
		{"who the console says it is", console, "", "GET", "/v1/me", "", 403, "MAST_NO_ROLE"},
		{"the funnel", console, "", "POST", "/v1/apps/demo/metrics:funnel", "{}", 403, "MAST_FORBIDDEN"},
		{"a release", console, "", "POST", "/v1/apps/demo/envs/prod/releases", `{"documentJson":"{}"}`, 403, "MAST_FORBIDDEN"},
		{"an app", console, "", "POST", "/v1/admin/apps", `{"appId":"new"}`, 403, "MAST_"},
		{"a token that does not hold", console, "nonsense", "GET", "/v1/me", "", 403, "MAST_NO_ROLE"},
		{"a token of another app", console, token(t, h, "demo", "u-1", "publisher"), "GET", "/v1/me", "", 403, "MAST_NO_ROLE"},
		{"the console's token, sent along", console, token(t, h, console, "u-boss", "viewer"), "GET", "/v1/me", "", 200, `"subject":"u-boss","name":"u-boss","role":"viewer"`},
		{"the app's own flags", "demo", "", "POST", "/v1/apps/demo/envs/prod:snapshot", `{}`, 200, `"valueJson"`},
		{"the app's own events", "demo", "", "POST", "/v1/apps/demo/events:ingest", `{"events":[{"eventId":"1","name":"viewed"}]}`, 200, `"accepted":1`},
		{"the edge", "demo", "", "POST", "/v1/edge/apps/demo/events", `{"events":[{"event_id":"2","name":"viewed","subject_id":"u-1"}]}`, 202, `"accepted":1`},
	} {
		if code, body := as(tt.app, "u-1", tt.credential, tt.method, tt.path, tt.body, "mast.publisher", "mast.settings"); code != tt.code || !strings.Contains(body, tt.want) {
			t.Errorf("%s = %d %s, want %d %s", tt.name, code, body, tt.code, tt.want)
		}
	}
}
