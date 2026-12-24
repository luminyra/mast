package mast

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/mast/internal/port/console"
)

func TestConsoleSettingsHoldNoSecret(t *testing.T) {
	c := defaults()
	c.Apps = []App{
		{ID: "shop", Webhook: &Webhook{URL: "https://hooks.example.com/in?token=sekret", Secret: "not a secret key: sekret"}},
		{ID: "blog"},
	}
	c.Archive.Silo = SiloArchiveConfig{Bucket: "cold", SecretAccessKey: "sekret"}
	got := c.consoleSettings("shop")
	if got.Webhook == nil || got.Webhook.Host != "hooks.example.com" || got.Webhook.Usable {
		t.Errorf("webhook = %+v, want the host and not usable", got.Webhook)
	}
	if got.Archive.Location != "cold" {
		t.Errorf("archive = %+v", got.Archive)
	}
	if b, err := json.Marshal(got); err != nil || strings.Contains(string(b), "sekret") {
		t.Errorf("settings leak a secret: %s, %v", b, err)
	}
	if c.consoleSettings("blog").Webhook != nil {
		t.Error("blog has shop's webhook")
	}
}

// The console tells the keys apart by what they may do and their end.
func TestConsoleSettingsListKeys(t *testing.T) {
	c := defaults()
	c.Apps = []App{{ID: "blog", Keys: []string{"mk_blog"}}, {
		ID: "shop", Keys: []string{"mk_AbCdEfGhIjKlMnOpQrStUvWxYz012345", "mk_change_me"},
		ReadKeys: map[string][]string{"prod": {"mr_AbCdEfGhIjKlMnOpQrStUvWxYz01wxyz"}, "dev": {"mr_1"}},
	}}
	want := []console.Key{{Kind: "publish", End: "2345"}, {Kind: "publish"}, {Kind: "read", Env: "dev"}, {Kind: "read", Env: "prod", End: "wxyz"}}
	if got := c.consoleSettings("shop").Keys; !slices.Equal(got, want) {
		t.Errorf("keys = %+v, want %+v", got, want)
	}
}

func TestConsoleAppNeedsIssuer(t *testing.T) {
	c := defaults()
	c.Database.URL = "postgres://localhost/mast"
	c.Apps = []App{{ID: "shop"}}
	c.Auth.ConsoleApp = "console"
	if err := c.Validate(); err == nil {
		t.Error("console_app without an issuer is accepted")
	}
	c.Auth.Issuer = "https://auth.example.com"
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	if got := c.TokenApps(); !slices.Equal(got, []string{"shop", "console"}) {
		t.Errorf("TokenApps = %v", got)
	}
	c.HTTP.CORSOrigins = []string{"https://console.example.com/"}
	if err := c.Validate(); err == nil {
		t.Error("an origin with a path is accepted")
	}
}

func TestTrustedOrigins(t *testing.T) {
	protection := trustedOrigins([]string{"https://console.example.com", "https://*.example.org", "*"})
	for origin, want := range map[string]bool{
		"https://console.example.com": true,
		"https://pages.example.org":   false,
		"https://evil.example.net":    false,
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "https://mast.example.com/v1/apps/shop/envs/prod/draft", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		if got := protection.Check(r) == nil; got != want {
			t.Errorf("a change from %s passes = %v, want %v", origin, got, want)
		}
	}
}
