package mast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/mast/internal/adapter/limits"
	appevents "github.com/luminyra/mast/internal/application/events"
)

// The console's app is one that ward knows.
func TestWarnings(t *testing.T) {
	ward := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/oauth2/token" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.PostFormValue("client_id") {
		case "console", "shop":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"error":"unsupported_grant_type"}`)
		case "busy":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"invalid_client"}`)
		}
	}))
	defer ward.Close()
	asked := false
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked = true
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"invalid_client"}`)
	}))
	defer elsewhere.Close()
	moved := map[int]*httptest.Server{}
	for _, status := range []int{http.StatusFound, http.StatusPermanentRedirect} { // The second would repeat the POST.
		moved[status] = httptest.NewServer(http.RedirectHandler(elsewhere.URL+"/oauth2/token", status))
		defer moved[status].Close()
	}
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	for _, tt := range []struct {
		issuer, app string
		want        []string
	}{
		{ward.URL, "console", nil},
		{ward.URL + "/", "console", nil},
		{"", "", nil},
		{ward.URL, "", []string{"is not set"}},
		{ward.URL, " console", []string{"has space around it"}},
		{ward.URL, "console\t", []string{"has space around it"}},
		{ward.URL, "consoel", []string{"does not exist"}},
		{ward.URL, "busy", []string{"was not looked up"}},
		{moved[302].URL, "consoel", []string{"was not looked up: " + moved[302].URL + "/oauth2/token redirects to " + elsewhere.URL + "/oauth2/token"}},
		{moved[308].URL, "console", []string{"was not looked up: " + moved[308].URL + "/oauth2/token redirects to " + elsewhere.URL + "/oauth2/token"}},
		{down.URL, "shop", []string{"was not looked up"}},
	} {
		c := defaults()
		c.Auth.Issuer, c.Auth.ConsoleApp = tt.issuer, tt.app
		got := c.Warnings(t.Context())
		ok := len(got) == len(tt.want)
		for i := range min(len(got), len(tt.want)) {
			ok = ok && strings.Contains(got[i], tt.want[i])
		}
		if !ok {
			t.Errorf("console_app %q at %q: %q, want %q", tt.app, tt.issuer, got, tt.want)
		}
	}
	if asked {
		t.Error("a redirect was followed")
	}

	a := defaults().Auth
	a.ConsoleApp = "shop"
	a.ViewerRoles, a.EditorRoles, a.PublisherRoles = []string{"mast.viewer"}, nil, []string{"mast.publisher"}
	if got := a.consoleServed([]string{"blog", "shop"}); !strings.Contains(got, "one of the roles mast.settings, mast.viewer, mast.publisher in that app") {
		t.Errorf("served, with roles of its own: %q", got)
	}
	if got := a.consoleServed([]string{"blog"}); got != "" {
		t.Errorf("not served: %q", got)
	}
}

func TestWardProbeResponse(t *testing.T) {
	const valid = `{"error":"unsupported_grant_type","future":true}`
	atLimit := valid + strings.Repeat(" ", (64<<10)-len(valid))
	for _, tc := range []struct {
		name, body, length string
		known              bool
	}{
		{"at limit", atLimit, "", true},
		{"over limit", atLimit + " ", "", false},
		{"second value", `{"error":"invalid_client"}` + valid, "", false},
		{"short read", valid, "65536", false},
		{"null", "null", "", false},
		{"unknown", `{"error":"private"}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.length != "" {
					w.Header().Set("Content-Length", tc.length)
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			known, err := knownToWard(t.Context(), srv.URL, "console")
			if known != tc.known || (err == nil) != tc.known || err != nil && strings.Contains(err.Error(), "private") {
				t.Fatal("unexpected probe result or unredacted response")
			}
		})
	}
}

// Whoever began to list mast's own names alone is told of the lists they left
// out, and nobody else is told anything.
func TestWarnsOfPlainRoles(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*Auth)
		want   []string
	}{
		"the defaults": {func(*Auth) {}, nil},
		"the plain names alone": {func(a *Auth) {
			a.ViewerRoles, a.EditorRoles, a.PublisherRoles = []string{"viewer"}, []string{"editor"}, []string{"publisher"}
		}, nil},
		"mast's own names alone": {func(a *Auth) {
			a.ViewerRoles, a.EditorRoles, a.PublisherRoles = []string{"mast.viewer"}, []string{"mast.editor"}, []string{"mast.publisher"}
		}, nil},
		"nobody edits": {func(a *Auth) {
			a.ViewerRoles, a.EditorRoles, a.PublisherRoles = []string{"mast.viewer"}, nil, []string{"flags-team"}
		}, nil},
		"publishers left out": {func(a *Auth) { a.ViewerRoles, a.EditorRoles = []string{"mast.viewer"}, []string{"mast.editor"} },
			[]string{"auth.publisher_roles still takes publisher, admin, operator,"}},
		"publishers alone": {func(a *Auth) { a.PublisherRoles = []string{"mast.publisher"} },
			[]string{"auth.viewer_roles still takes viewer,", "auth.editor_roles still takes editor,"}},
	} {
		a := defaults().Auth
		tt.change(&a)
		got := a.plainRoles()
		ok := len(got) == len(tt.want)
		for i := range min(len(got), len(tt.want)) {
			ok = ok && strings.HasPrefix(got[i], tt.want[i])
		}
		if !ok {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// mast says once that it stands behind a proxy it was not told of, also when
// it was told of others.
func TestWarnsOfAProxyOnce(t *testing.T) {
	prefixes := func(list ...string) (out []netip.Prefix) {
		for _, p := range list {
			out = append(out, netip.MustParsePrefix(p))
		}
		return out
	}
	for name, tt := range map[string]struct {
		trusted []netip.Prefix
		peer    string
		warns   int
		from    string // what the log says of the peer
	}{
		// It may be a visitor's, who sent the header without any proxy.
		"none listed":         {nil, "198.51.100.7:1234", 1, `from="a public address"`},
		"another listed":      {prefixes("192.168.0.0/16", "2001:db8::/32"), "10.0.0.7:1234", 1, "from=10.0.0.7"},
		"listed":              {prefixes("10.0.0.0/8", "198.51.100.0/24"), "198.51.100.7:1234", 0, ""},
		"listed, mapped":      {prefixes("198.51.100.0/24"), "[::ffff:198.51.100.7]:1234", 0, ""},
		"listed, with a zone": {prefixes("fe80::/10"), "[fe80::1%eth0]:1234", 0, ""},
		"no address":          {prefixes("0.0.0.0/0"), "@", 1, `from="no address`},
	} {
		var log bytes.Buffer
		served := 0
		h := warnOfProxy(tt.trusted, slog.New(slog.NewTextHandler(&log, nil)))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
		for _, forwarded := range []string{"", "192.0.2.1", "192.0.2.2"} {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			r.RemoteAddr = tt.peer
			if forwarded != "" {
				r.Header.Set("X-Forwarded-For", forwarded)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if n := strings.Count(log.String(), "http.trusted_proxies"); n != min(served-1, tt.warns) {
				t.Errorf("%s, after %d requests: %d warnings: %s", name, served, n, &log)
			}
		}
		if !strings.Contains(log.String(), tt.from) || strings.Contains(log.String(), "198.51.100") {
			t.Errorf("%s: the log says %s", name, &log)
		}
		if served != 3 {
			t.Errorf("%s: %d requests served, want all 3", name, served)
		}
	}
}

// When events cannot be counted, the log says why and not whose they are.
func TestLimitsLogNobody(t *testing.T) {
	var log bytes.Buffer
	limiter, err := limits.New(away{}, limits.Config{Client: 500, Window: time.Hour}, warnOfLimits(slog.New(slog.NewTextHandler(&log, nil))))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := limiter.Allow(t.Context(), appevents.LimitClient, "shop:address:203.0.113.1", 1); err != nil {
		t.Fatal(err)
	}
	if got := log.String(); !strings.Contains(got, "the database is away") || strings.Contains(got, "203.0.113.1") {
		t.Errorf("the log says %s", got)
	}
}

// away is a store of counters that does not answer.
type away struct{}

func (away) Add(_ context.Context, key string, _ int64, _ time.Duration) (int64, error) {
	return 0, fmt.Errorf("add to counter %q: %w", key, errors.New("the database is away"))
}

func (a away) Load(ctx context.Context, key string) (int64, error) { return a.Add(ctx, key, 0, 0) }
