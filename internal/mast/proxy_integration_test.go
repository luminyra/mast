//go:build integration

package mast

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/cask/casktest"
)

// Behind a proxy that http.trusted_proxies lists, each visitor has a limit of
// their own and nothing is logged of them. Behind one that it does not list,
// they share the proxy's, and the log says so.
func TestVisitorsBehindAProxy(t *testing.T) {
	t.Parallel()
	// All that one visitor may report.
	all := strings.TrimSuffix(strings.Repeat(`{"name":"viewed","anonymousId":"a-1"},`, 500), ",")
	for name, tt := range map[string]struct {
		trusted string
		second  int // the answer to the second visitor
		warns   int
	}{
		"listed":     {"127.0.0.0/8", http.StatusAccepted, 0},
		"not listed": {"10.0.0.0/8", http.StatusTooManyRequests, 1},
	} {
		node := 23 + tt.warns
		r, err := start(t, casktest.URL(t, "MAST_TEST_DATABASE_URL"), node, "[limits]\nclient_per_window = 500\nwindow = \"1h\"\n[[apps]]\nid = \"shop\"\n", "MAST_HTTP_TRUSTED_PROXIES="+tt.trusted)
		if err != nil {
			t.Fatal(err)
		}
		report := func(visitor string) int {
			t.Helper()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+r.addrs["http"].String()+"/v1/edge/apps/shop/events",
				strings.NewReader(`{"events":[`+all+`]}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Forwarded-For", visitor)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			if body, err := io.ReadAll(resp.Body); err != nil {
				t.Fatalf("%s, %v", body, err)
			}
			return resp.StatusCode
		}
		if got := report("203.0.113.1"); got != http.StatusAccepted {
			t.Errorf("%s: the first visitor got %d", name, got)
		}
		if got := report("203.0.113.1"); got != http.StatusTooManyRequests {
			t.Errorf("%s: the first visitor got %d a second time", name, got)
		}
		if got := report("203.0.113.2"); got != tt.second {
			t.Errorf("%s: another visitor got %d, want %d", name, got, tt.second)
		}
		log := r.log.String()
		if n := strings.Count(log, "http.trusted_proxies"); n != tt.warns {
			t.Errorf("%s: %d warnings, want %d:\n%s", name, n, tt.warns, log)
		}
		if strings.Contains(log, "203.0.113.") {
			t.Errorf("%s: the log has a visitor's address:\n%s", name, log)
		}
	}
}
