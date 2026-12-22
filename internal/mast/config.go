// Package mast assembles and runs the mast process: configuration, adapters,
// gRPC/HTTP/edge listeners, outbox relay, webhook dispatcher, metric rollups,
// cold archival, and Luminyra platform NATS event consumers.
package mast

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/api/event"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
)

// Config holds the full mast service configuration.
type Config struct {
	Apps      []App                   `toml:"apps" reload:"restart"`
	Operators map[string]string       `toml:"operators" secret:"true" reload:"restart"`
	Auth      Auth                    `toml:"auth" env:"AUTH" reload:"restart"`
	Database  cask.PoolConfig         `toml:"database" env:"DATABASE" reload:"restart"`
	NATS      dovenats.Connection     `toml:"nats" env:"NATS" reload:"restart"`
	Events    EventsConfig            `toml:"events" env:"EVENTS" reload:"restart"`
	Platform  []platform.SourceConfig `toml:"platform" reload:"restart"`
	Webhooks  WebhooksConfig          `toml:"webhooks" env:"WEBHOOKS" reload:"restart"`
	Archive   ArchiveConfig           `toml:"archive" env:"ARCHIVE" reload:"restart"`
	Rollup    RollupConfig            `toml:"rollup" env:"ROLLUP" reload:"restart"`
	Limits    LimitsConfig            `toml:"limits" env:"LIMITS" reload:"restart"`
	NodeID    int64                   `toml:"node_id" env:"NODE_ID" default:"1" reload:"restart"`
	HTTP      HTTPConfig              `toml:"http" env:"HTTP" reload:"restart"`
	GRPC      GRPCConfig              `toml:"grpc" env:"GRPC" reload:"restart"`
	Internal  InternalConfig          `toml:"internal" env:"INTERNAL" reload:"restart"`
	Log       sl.Config               `toml:"log" env:"LOG" reload:"restart"`
	Telemetry telemetry.Config        `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	Lifecycle srv.Config              `toml:"lifecycle" env:"LIFECYCLE" reload:"restart"`
	Discovery discovery.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	Identity  workload.Config         `toml:"identity" env:"IDENTITY" reload:"restart"`
}

// App configures one ward application served by mast.
type App struct {
	ID      string   `toml:"id"`
	Keys    []string `toml:"keys" secret:"true"`
	Webhook *Webhook `toml:"webhook"`
}

// Webhook configures an app's outbound Standard Webhooks endpoint.
type Webhook struct {
	URL    string   `toml:"url"`
	Secret string   `toml:"secret" secret:"true"`
	Events []string `toml:"events"`
}

// Auth configures ward JWT verification and optional quay gateway pass headers.
type Auth struct {
	Issuer         string          `toml:"issuer" env:"ISSUER"`
	JWKSURL        string          `toml:"jwks_url" env:"JWKS_URL"`
	JWKS           seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway         time.Duration   `toml:"leeway" env:"LEEWAY"`
	GatewaySecrets []string        `toml:"gateway_secrets" secret:"true"`
	// ConsoleApp is the ID of the ward app that the web console signs in
	// to. Its users' roles viewer, editor and publisher count in every app
	// listed here. Empty leaves the console without a sign-in.
	ConsoleApp string `toml:"console_app" env:"CONSOLE_APP"`
}

// EventsConfig controls mast's outbound JetStream event publishing.
type EventsConfig struct {
	Enabled       bool          `toml:"enabled" env:"ENABLED"`
	Stream        string        `toml:"stream" env:"STREAM" default:"MAST_EVENTS"`
	SubjectPrefix string        `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"mast.events"`
	MaxAge        time.Duration `toml:"max_age" env:"MAX_AGE" default:"168h"`
	Interval      time.Duration `toml:"interval" env:"INTERVAL" default:"1s"`
	Concurrency   int           `toml:"concurrency" env:"CONCURRENCY" default:"4"`
	Retention     time.Duration `toml:"retention" env:"RETENTION" default:"24h"`
}

// WebhooksConfig controls hail outbound webhook delivery.
type WebhooksConfig struct {
	Lifetime             time.Duration `toml:"lifetime" env:"LIFETIME" default:"24h"`
	Timeout              time.Duration `toml:"timeout" env:"TIMEOUT" default:"10s"`
	AllowPrivateNetworks bool          `toml:"allow_private_networks" env:"ALLOW_PRIVATE_NETWORKS"`
}

// ArchiveConfig controls cold event export to silo (S3/R2/MinIO) or a local dir.
type ArchiveConfig struct {
	Enabled   bool              `toml:"enabled" env:"ENABLED"`
	Dir       string            `toml:"dir" env:"DIR"`
	Silo      SiloArchiveConfig `toml:"silo" env:"SILO"`
	Prefix    string            `toml:"prefix" env:"PREFIX"`
	Every     time.Duration     `toml:"every" env:"EVERY" default:"10m"`
	HotMaxAge time.Duration     `toml:"hot_max_age" env:"HOT_MAX_AGE" default:"720h"`
	BatchSize int               `toml:"batch_size" env:"BATCH_SIZE" default:"10000"`
}

// SiloArchiveConfig holds optional S3/R2/MinIO credentials when archive.enabled is true.
type SiloArchiveConfig struct {
	Endpoint        string `toml:"endpoint" env:"ENDPOINT"`
	Region          string `toml:"region" env:"REGION"`
	Bucket          string `toml:"bucket" env:"BUCKET"`
	AccessKeyID     string `toml:"access_key_id" env:"ACCESS_KEY_ID" secret:"true"`
	SecretAccessKey string `toml:"secret_access_key" env:"SECRET_ACCESS_KEY" secret:"true"`
	PathStyle       bool   `toml:"path_style" env:"PATH_STYLE"`
}

// RollupConfig controls how often the metric series are brought up to date:
// the hours every Every, the days, which take longer to count, every DayEvery.
type RollupConfig struct {
	Every    time.Duration `toml:"every" env:"EVERY" default:"1m"`
	DayEvery time.Duration `toml:"day_every" env:"DAY_EVERY" default:"15m"`
}

// LimitsConfig caps event ingest throughput per app.
type LimitsConfig struct {
	IngestPerWindow int           `toml:"ingest_per_window" env:"INGEST_PER_WINDOW" default:"10000"`
	Window          time.Duration `toml:"window" env:"WINDOW" default:"1m"`
}

// HTTPConfig controls the HTTP/JSON + edge listener.
type HTTPConfig struct {
	Addr           string         `toml:"addr" env:"ADDR" default:":8080"`
	CORSOrigins    []string       `toml:"cors_origins" env:"CORS_ORIGINS"`
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES"`
}

// GRPCConfig controls the gRPC listener.
type GRPCConfig struct {
	Addr string `toml:"addr" env:"ADDR" default:":9090"`
}

// InternalConfig controls /livez, /readyz, and /metrics.
type InternalConfig struct {
	Addr     string `toml:"addr" env:"ADDR" default:":9100"`
	Disabled bool   `toml:"disabled" env:"DISABLED"`
}

// Defaults returns the baseline configuration before file and env overrides.
func Defaults() Config {
	return Config{
		NodeID: 1,
		Events: EventsConfig{
			Stream:        "MAST_EVENTS",
			SubjectPrefix: event.DefaultSubjectPrefix,
			MaxAge:        7 * 24 * time.Hour,
			Interval:      time.Second,
			Concurrency:   4,
			Retention:     24 * time.Hour,
		},
		Webhooks: WebhooksConfig{
			Lifetime: 24 * time.Hour,
			Timeout:  10 * time.Second,
		},
		Archive: ArchiveConfig{
			Every:     10 * time.Minute,
			HotMaxAge: 30 * 24 * time.Hour,
			BatchSize: 10000,
		},
		Rollup: RollupConfig{
			Every:    time.Minute,
			DayEvery: 15 * time.Minute,
		},
		Limits: LimitsConfig{
			IngestPerWindow: 10000,
			Window:          time.Minute,
		},
		HTTP:     HTTPConfig{Addr: ":8080"},
		GRPC:     GRPCConfig{Addr: ":9090"},
		Internal: InternalConfig{Addr: ":9100"},
	}
}

// Validate checks configuration invariants.
func (c Config) Validate() error {
	if c.Auth.ConsoleApp != "" && c.Auth.Issuer == "" {
		return errors.New("auth.console_app needs auth.issuer, the ward that signs its users in")
	}
	if err := (trans.CORSConfig{AllowedOrigins: c.HTTP.CORSOrigins}).Validate(); err != nil {
		return fmt.Errorf("http.cors_origins: %w", err)
	}
	return veto.All(
		veto.Field("database.url", c.Database.URL, veto.Required),
		veto.Field("http.addr", c.HTTP.Addr, veto.Required),
	)
}

// AppIDs returns every configured app ID.
func (c Config) AppIDs() []string {
	out := make([]string, 0, len(c.Apps))
	for _, a := range c.Apps {
		out = append(out, a.ID)
	}
	return out
}

// TokenApps returns the ward apps whose access tokens are accepted: those
// served, and the web console's.
func (c Config) TokenApps() []string {
	out := c.AppIDs()
	if a := c.Auth.ConsoleApp; a != "" && !slices.Contains(out, a) {
		out = append(out, a)
	}
	return out
}

// AppKeys maps app ID to its configured mk_ backend keys.
func (c Config) AppKeys() map[string][]string {
	out := make(map[string][]string, len(c.Apps))
	for _, a := range c.Apps {
		out[a.ID] = a.Keys
	}
	return out
}

// WebhookEndpoints returns hail endpoints indexed by app ID.
func (c Config) WebhookEndpoints() map[string]hail.Endpoint {
	out := map[string]hail.Endpoint{}
	for _, a := range c.Apps {
		if a.Webhook == nil || a.Webhook.URL == "" {
			continue
		}
		sec, err := hail.ParseSecret(a.Webhook.Secret)
		if err != nil {
			continue
		}
		out[a.ID] = hail.Endpoint{URL: a.Webhook.URL, Secrets: []hail.Secret{sec}, Types: a.Webhook.Events}
	}
	return out
}

// AcceptsWebhook reports whether app subscribes to event type t.
func (c Config) AcceptsWebhook(app string, t event.Type) bool {
	for _, a := range c.Apps {
		if a.ID != app || a.Webhook == nil || a.Webhook.URL == "" {
			continue
		}
		if len(a.Webhook.Events) == 0 {
			return true
		}
		if slices.ContainsFunc(a.Webhook.Events, t.Matches) {
			return true
		}
	}
	return false
}

// ParseConfigPath extracts -config from args.
func ParseConfigPath(args []string, out io.Writer) (string, error) {
	fs := flag.NewFlagSet("mast", flag.ContinueOnError)
	fs.SetOutput(out)
	path := fs.String("config", "deploy/mast.toml", "path to TOML configuration file")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	return *path, nil
}

// Load reads and validates Config once (used by `mast check`).
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	live, err := WatchConfig(args, lookup, out)
	if err != nil {
		return Config{}, err
	}
	return *live.Get(), nil
}

// WatchConfig loads Config from defaults, TOML file, and MAST_ env vars, and watches for changes.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	path, err := ParseConfigPath(args, out)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, srv.UsageError(err)
	}
	var sources []conf.Source
	if path != "" {
		sources = append(sources, conf.File(path, toml.Unmarshal))
	}
	sources = append(sources, conf.Env("MAST"))
	_ = lookup
	var triggers []conf.Trigger
	if path != "" {
		triggers = append(triggers, conf.Poll(path, 2*time.Second))
	}
	triggers = append(triggers, conf.Signal(syscall.SIGHUP))
	live, err := conf.Watch[Config](conf.Reload{
		Sources:  sources,
		Triggers: triggers,
	})
	if err != nil {
		return nil, srv.UsageError(fmt.Errorf("config: %w", err))
	}
	return live, nil
}
