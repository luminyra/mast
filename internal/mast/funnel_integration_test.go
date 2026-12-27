//go:build integration

package mast

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
)

func TestFunnelHTTP(t *testing.T) {
	r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), 51,
		shop+"read_keys.prod = [\""+readKey1+"\"]\n[[apps]]\nid = \"other\"\nkeys = [\"mk_other\"]\n", "")
	if err != nil {
		t.Fatal(err)
	}
	const (
		ingest = "/events:ingest"
		alias  = "/identities:alias"
		funnel = "/metrics:funnel"
		entry  = `{"events":[{"eventId":"beacon:entry","name":"landing","source":"beacon","anonymousId":"beacon_v","propertiesJson":"{\"channel\":\"mail\"}"}]}`
		link   = `{"anonymousId":"beacon_v","subjectId":"u"}`
	)
	now := time.Now()
	query := fmt.Sprintf(`{"source":"beacon","env":"prod","steps":["landing"],"channel":"mail","startTime":%q,"endTime":%q}`,
		now.Add(-time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339))
	for _, tc := range []struct {
		key, path, body string
		code            int
		want            string
	}{
		{readKey1, ingest, entry, 403, "MAST_FORBIDDEN"},
		{readKey1, ingest, `{"events":[{"name":"event","eventId":"beacon:entry","subjectId":"u"}]}`, 403, "MAST_FORBIDDEN"},
		{readKey1, ingest, `{"events":[{"name":"event","subjectId":"anon:beacon_v"}]}`, 403, "MAST_FORBIDDEN"},
		{readKey1, alias, link, 403, "MAST_FORBIDDEN"},
		{"mk_test", ingest, strings.Replace(entry, "beacon_v", "public", 1), 200, `"rejected":1`},
		{"mk_test", ingest, entry, 200, `"accepted":1`},
		{"mk_test", ingest, entry, 200, `"deduplicated":1`},
		{"mk_test", alias, link, 200, `"linked":true`},
		{"mk_test", alias, link, 200, `"linked":true`},
		{"mk_test", alias, `{"anonymousId":"beacon_v","subjectId":"another"}`, 409, "MAST_CONFLICT"},
		{"mk_test", ingest, `{"events":[{"eventId":"beacon:next","name":"landing","source":"beacon","subjectId":"u","propertiesJson":"{\"channel\":\"mail\"}"}]}`, 200, `"accepted":1`},
		{"", funnel, query, 401, "MAST_UNAUTHENTICATED"},
		{"mk_other", funnel, query, 403, "MAST_FORBIDDEN"},
		{readKey1, funnel, query, 403, "MAST_READ_ONLY_KEY"},
		{"mk_test", funnel, query + "{}", 400, "MAST_INVALID_ARGUMENT"},
		{"mk_test", funnel, strings.Replace(query, "channel", "chanmel", 1), 400, "MAST_INVALID_ARGUMENT"},
		{"mk_test", funnel, strings.Replace(query, `"channel"`, `"referral":"true","channel"`, 1), 200, `"count":0`},
		{"mk_test", funnel, query, 200, `{"steps":[{"name":"landing","count":2,"unique":1,"reached":1}]}`},
	} {
		status, body := post(t, r, "/v1/apps/shop"+tc.path, tc.key, tc.body)
		if status != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("%s %s: got %d %s, want %d containing %q", tc.path, tc.body, status, body, tc.code, tc.want)
		}
	}
}
