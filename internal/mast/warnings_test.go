package mast

import (
	"fmt"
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
}
