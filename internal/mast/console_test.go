package mast

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// The names of roles are settings: a file or a variable that has them
// replaces the defaults, which take the plain names too.
func TestConsoleRoles(t *testing.T) {
	const file = `apps = [{ id = "shop" }]
[database]
url = "postgres://localhost/mast"
[auth]
issuer = "https://auth.example.com"
console_app = "console"
`
	load := func(more string, env map[string]string) (Auth, error) {
		path := filepath.Join(t.TempDir(), "mast.toml")
		if err := os.WriteFile(path, []byte(file+more), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load([]string{"-config", path}, func(k string) (string, bool) { v, ok := env[k]; return v, ok }, io.Discard)
		return c.Auth, err
	}
	for name, tt := range map[string]struct {
		file string
		env  map[string]string
		want [3][]string
	}{
		"defaults": {"", nil, [3][]string{{"mast.viewer", "viewer"}, {"mast.editor", "editor"}, {"mast.publisher", "publisher", "admin", "operator"}}},
		"file": {"viewer_roles = []\neditor_roles = [\"mast.editor\"]\npublisher_roles = [\"mast.publisher\"]\n", nil,
			[3][]string{{}, {"mast.editor"}, {"mast.publisher"}}},
		"environment": {"", map[string]string{"MAST_AUTH_VIEWER_ROLES": "mast.viewer, support", "MAST_AUTH_EDITOR_ROLES": "mast.editor", "MAST_AUTH_PUBLISHER_ROLES": "mast.publisher"},
			[3][]string{{"mast.viewer", "support"}, {"mast.editor"}, {"mast.publisher"}}},
	} {
		a, err := load(tt.file, tt.env)
		if err != nil || !slices.Equal(a.ViewerRoles, tt.want[0]) || !slices.Equal(a.EditorRoles, tt.want[1]) || !slices.Equal(a.PublisherRoles, tt.want[2]) {
			t.Errorf("%s: %q, %q, %q, %v; want %q", name, a.ViewerRoles, a.EditorRoles, a.PublisherRoles, err, tt.want)
		}
	}
	for more, field := range map[string]string{
		`viewer_roles = [""]`:                                        "auth.viewer_roles[0]",
		`editor_roles = ["mast.editor", " editor"]`:                  "auth.editor_roles[1]",
		"viewer_roles = []\neditor_roles = []\npublisher_roles = []": "auth.publisher_roles",
	} {
		if _, err := load(more, nil); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: %v, want an error of %s", more, err, field)
		}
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
