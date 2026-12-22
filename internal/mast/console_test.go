package mast

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestConsoleSettingsHoldNoSecret(t *testing.T) {
	c := Defaults()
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

func TestConsoleAppNeedsIssuer(t *testing.T) {
	c := Defaults()
	c.Database.URL = "postgres://localhost/mast"
	c.Auth.ConsoleApp = "console"
	if err := c.Validate(); err == nil {
		t.Error("console_app without an issuer is accepted")
	}
	c.Auth.Issuer = "https://auth.example.com"
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	c.Apps = []App{{ID: "shop"}}
	if got := c.TokenApps(); !slices.Equal(got, []string{"shop", "console"}) {
		t.Errorf("TokenApps = %v", got)
	}
	c.HTTP.CORSOrigins = []string{"https://console.example.com/"}
	if err := c.Validate(); err == nil {
		t.Error("an origin with a path is accepted")
	}
}
