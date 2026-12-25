//go:build integration

package mast

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
)

// Behind a proxy that http.trusted_proxies lists, each visitor has a limit of
// their own and nothing is logged of them. Behind one that it does not list,
// they share the proxy's, and the log says so.
func TestVisitorsBehindAProxy(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		trusted string
		limited []string // the addresses that events are counted for
		warns   int
	}{
		"listed":     {"127.0.0.0/8", []string{"203.0.113.1", "203.0.113.2"}, 0},
		"not listed": {"10.0.0.0/8", []string{"127.0.0.1"}, 1},
	} {
		url := casktest.URL(t, "MAST_TEST_DATABASE_URL")
		r, err := start(t, url, 23+tt.warns, "[limits]\nwindow = \"1h\"\n[[apps]]\nid = \"shop\"\n", "MAST_HTTP_TRUSTED_PROXIES="+tt.trusted)
		if err != nil {
			t.Fatal(err)
		}
		db, err := cask.Open("pgx", cask.PoolConfig{URL: url}, cask.Config{Dialect: cask.Postgres})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		report := func(visitor string) {
			t.Helper()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+r.addrs["http"].String()+"/v1/edge/apps/shop/events",
				strings.NewReader(`{"events":[{"name":"viewed","anonymousId":"a-1"}]}`))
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
			if body, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != http.StatusAccepted {
				t.Fatalf("%s: %s got %d %s, %v", name, visitor, resp.StatusCode, body, err)
			}
		}
		// A database that is busy may not count at once.
		eventually(t, "both to be counted, "+name, func() bool {
			report("203.0.113.1")
			report("203.0.113.2")
			counted, err := db.List[string](t.Context(), `
				SELECT DISTINCT substring(counter_key FROM 'address:([0-9.]+)') FROM mast_limits WHERE counter_key LIKE 'mast.client:%' ORDER BY 1`)
			if err != nil {
				t.Fatal(err)
			}
			return slices.Equal(counted, tt.limited)
		})
		log := r.log.String()
		if n := strings.Count(log, "http.trusted_proxies"); n != tt.warns {
			t.Errorf("%s: %d warnings, want %d:\n%s", name, n, tt.warns, log)
		}
		if strings.Contains(log, "203.0.113.") {
			t.Errorf("%s: the log has a visitor's address:\n%s", name, log)
		}
	}
}
