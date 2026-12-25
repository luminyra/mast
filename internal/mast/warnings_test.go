package mast

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The console's app is one that ward knows and that mast does not serve.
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
		{ward.URL, "shop", []string{"is also served"}},
		{ward.URL, "consoel", []string{"does not exist"}},
		{ward.URL, "busy", []string{"was not looked up"}},
		{moved[302].URL, "consoel", []string{"was not looked up: " + moved[302].URL + "/oauth2/token redirects to " + elsewhere.URL + "/oauth2/token"}},
		{moved[308].URL, "console", []string{"was not looked up: " + moved[308].URL + "/oauth2/token redirects to " + elsewhere.URL + "/oauth2/token"}},
		{down.URL, "shop", []string{"is also served", "was not looked up"}},
	} {
		c := defaults()
		c.Apps = []App{{ID: "shop"}}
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
}

// mast says once that it stands behind a proxy it was not told of.
func TestWarnsOfAProxyOnce(t *testing.T) {
	var log bytes.Buffer
	served := 0
	h := warnOfProxy(slog.New(slog.NewTextHandler(&log, nil)))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
	for _, forwarded := range []string{"", "192.0.2.1", "192.0.2.2"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		if forwarded != "" {
			r.Header.Set("X-Forwarded-For", forwarded)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if n := strings.Count(log.String(), "http.trusted_proxies"); n != min(served-1, 1) {
			t.Errorf("after %d requests: %d warnings: %s", served, n, &log)
		}
	}
	if served != 3 {
		t.Errorf("%d requests served, want all 3", served)
	}
}
