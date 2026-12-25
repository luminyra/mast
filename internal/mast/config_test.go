package mast

import (
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/veto"
)

const testSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"

// sealKey is a key for [secrets].
const sealKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

// defaults returns the configuration of the default tags alone, which Load
// returns with the error that it lacks a database and apps.
func defaults() Config {
	c, _ := conf.Load[Config]()
	return c
}

func validConfig() Config {
	c := defaults()
	c.Database.URL = "postgres://localhost/mast"
	c.NATS.URL = "nats://127.0.0.1:4222"
	c.Secrets.Key = sealKey
	c.Operators = map[string]string{"ops": "mo_1"}
	return c
}

// A setting that would leave mast running without what it was meant to turn
// on is an error at startup and in mast check.
func TestConfigRefuses(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	for field, change := range map[string]func(c *Config){
		"secrets.key":                func(c *Config) { c.Secrets.Key = "" },
		"secrets.key_file":           func(c *Config) { c.Secrets.KeyFile = "/nowhere/secrets.key" },
		"webhooks.allow_networks[0]": func(c *Config) { c.Webhooks.AllowNetworks = make([]netip.Prefix, 1) },
		"operators.ops":              func(c *Config) { c.Operators["ops"] = "mk_3" },
		"operators.ops2":             func(c *Config) { c.Operators["ops2"] = "mo_1" },
		"auth.issuer":                func(c *Config) { c.Auth.GatewaySecrets = []string{strings.Repeat("a", 44)} },
		"auth.gateway_secrets[0]":    func(c *Config) { c.Auth.Issuer, c.Auth.GatewaySecrets = "https://a.example.com", []string{"short"} },
		"auth.jwks_url":              func(c *Config) { c.Auth.Issuer, c.Auth.JWKSURL = "https://a.example.com", "a.example.com/jwks" },
		"platform[0].name":           func(c *Config) { c.Platform = []platform.SourceConfig{{Name: "weir", Stream: "WEIR"}} },
		"platform[0].stream":         func(c *Config) { c.Platform = []platform.SourceConfig{{Name: "till"}} },
		"platform[0].env":            func(c *Config) { c.Platform = []platform.SourceConfig{{Name: "till", Stream: "T", Env: "Prod"}} },
		"platform[1]": func(c *Config) {
			c.Platform = []platform.SourceConfig{{Name: "till", Stream: "T"}, {Name: "till", Stream: "T", Env: "dev"}}
		},
		"nats.url":         func(c *Config) { c.Events.Enabled, c.NATS.URL = true, "" },
		"events.stream":    func(c *Config) { c.Events.Enabled, c.Events.Stream = true, "" },
		"events.interval":  func(c *Config) { c.Events.Enabled, c.Events.Interval = true, 0 },
		"webhooks.timeout": func(c *Config) { c.Webhooks.Timeout = 0 },
		"archive":          func(c *Config) { c.Archive.Enabled = true },
		"archive.dir":      func(c *Config) { c.Archive.Enabled, c.Archive.Dir, c.Archive.Silo.Bucket = true, "/srv", "cold" },
		"archive.silo.access_key_id": func(c *Config) {
			c.Archive.Enabled, c.Archive.Silo.Bucket, c.Archive.Silo.SecretAccessKey = true, "cold", "s"
		},
		"archive.hot_max_age":        func(c *Config) { c.Archive.Enabled, c.Archive.Dir, c.Archive.HotMaxAge = true, "/srv", 0 },
		"archive.batch_size":         func(c *Config) { c.Archive.Enabled, c.Archive.Dir, c.Archive.BatchSize = true, "/srv", -1 },
		"ward.origin":                func(c *Config) { c.Ward.Origin = "ward.example.com" },
		"archive.erase_every":        func(c *Config) { c.Archive.Enabled, c.Archive.Dir, c.Archive.EraseEvery = true, "/srv", 0 },
		"rollup.every":               func(c *Config) { c.Rollup.Every = 0 },
		"rollup":                     func(c *Config) { c.Archive.Enabled, c.Archive.Dir, c.Rollup.DayEvery = true, "/srv", 72*time.Hour },
		"limits.ingest_per_window":   func(c *Config) { c.Limits.IngestPerWindow = -1 },
		"retention.instances":        func(c *Config) { c.Retention.Instances = 30 * time.Second },
		"retention.rejected_events":  func(c *Config) { c.Retention.RejectedEvents = 0 },
		"limits.window":              func(c *Config) { c.Limits.Window = 0 },
		"limits.client_per_window":   func(c *Config) { c.Limits.ClientPerWindow = 499 },
		"limits.users_per_window":    func(c *Config) { c.Limits.UsersPerWindow = 499 },
		"limits.visitors_per_window": func(c *Config) { c.Limits.VisitorsPerWindow = -1 },
		"node_id":                    func(c *Config) { c.NodeID = 1024 },
		"http.addr":                  func(c *Config) { c.HTTP.Addr = "8080" },
		"grpc.addr":                  func(c *Config) { c.GRPC.Addr = "" },
		"internal.addr":              func(c *Config) { c.Internal.Addr = "" },
	} {
		c := validConfig()
		change(&c)
		var invalid *veto.Error
		if err := c.Validate(); !errors.As(err, &invalid) {
			t.Errorf("%s is accepted: %v", field, err)
		} else if len(invalid.Violations) != 1 || invalid.Violations[0].Field != field {
			t.Errorf("%s = %v", field, err)
		}
	}
	// What is off needs no settings, and all that is wrong is told at once.
	c := validConfig()
	c.Limits = LimitsConfig{}
	c.Internal = InternalConfig{Disabled: true}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	c.NATS.URL = "nats"
	if err := c.Validate(); err != nil {
		t.Errorf("nats.url without events: %v", err)
	}
	c.Events.Enabled = true
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "nats.url must be a URL") {
		t.Errorf("nats.url of a host alone: %v", err)
	}
	c.Events.Enabled = false
	c.Operators["ops"], c.GRPC.Addr = "mk_1", ""
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "operators.ops") || !strings.Contains(err.Error(), "grpc.addr") {
		t.Errorf("Validate = %v, want both problems", err)
	}
}

// A file from before the apps were in the database says what to do, and none of
// its keys.
func TestOldConfigNamesTheImport(t *testing.T) {
	for _, old := range []string{
		"[[apps]]\nid = \"shop\"\nkeys = [\"mk_AbCdEfGhIjKlMnOp\"]\n",
		"[ward]\nsecret_keys = { shop = \"sk_AbCdEfGhIjKlMnOp\" }\n",
	} {
		path := filepath.Join(t.TempDir(), "mast.toml")
		if err := os.WriteFile(path, []byte("[database]\nurl = \"postgres://localhost/mast\"\n"+old), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load([]string{"-config", path}, func(string) (string, bool) { return "", false }, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "mast import") || strings.Contains(err.Error(), "AbCdEfGh") {
			t.Errorf("%s = %v", old, err)
		}
	}
}

func TestReferenceConfigIsValid(t *testing.T) {
	env := func(k string) (string, bool) { return sealKey, k == "MAST_SECRETS_KEY" }
	if _, err := Load([]string{"-config", "../../deploy/mast.toml"}, env, io.Discard); err != nil {
		t.Error(err)
	}
}

func TestLoadReadsLookup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mast.toml")
	if err := os.WriteFile(path, []byte("[secrets]\nkey = \""+sealKey+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"MAST_DATABASE_URL": "postgres://db.example.com/mast", "MAST_ROLLUP_EVERY": "5m"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Setenv("MAST_ROLLUP_EVERY", "7m")
	c, err := Load([]string{"-config", path}, lookup, io.Discard)
	if err != nil || c.Database.URL != env["MAST_DATABASE_URL"] || c.Rollup.Every != 5*time.Minute {
		t.Errorf("Load = %+v, %+v, %v", c.Database, c.Rollup, err)
	}
}

// The secret keys do not go over an open network unless one says so.
func TestWardOrigin(t *testing.T) {
	for origin, ok := range map[string]bool{"https://ward.example.com": true, "http://127.0.0.1:8080": true, "http://ward.example.com": false} {
		c := validConfig()
		c.Ward.Origin = origin
		if err := c.Validate(); (err == nil) != ok {
			t.Errorf("%s = %v", origin, err)
		}
		if c.Auth.JWKS.AllowHTTP = true; c.Validate() != nil {
			t.Errorf("%s is refused with allow_http", origin)
		}
	}
}
