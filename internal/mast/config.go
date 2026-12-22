// Package mast assembles and runs the mast process: configuration, adapters,
// gRPC/HTTP/edge listeners, outbox relay, webhook dispatcher, metric rollups,
// cold archival, and Luminyra platform NATS event consumers.
package mast

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/api/event"
	appflags "github.com/luminyra/mast/internal/application/flags"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/ordo"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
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
	Retention RetentionConfig         `toml:"retention" env:"RETENTION" reload:"restart"`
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

// RetentionConfig controls how long things that nobody deletes are kept.
type RetentionConfig struct {
	// Instances is how long a backend is listed after its last report.
	Instances time.Duration `toml:"instances" env:"INSTANCES" default:"2m"`
	// RejectedEvents is how long the record of an event that mast did not
	// take is kept.
	RejectedEvents time.Duration `toml:"rejected_events" env:"REJECTED_EVENTS" default:"168h"`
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
		Retention: RetentionConfig{
			Instances:      appflags.DefaultInstanceTTL,
			RejectedEvents: 7 * 24 * time.Hour,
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

var appPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type problems struct{ list []veto.Violation }

func (p *problems) add(field, format string, args ...any) {
	p.list = append(p.list, veto.Violation{Field: field, Reason: "INVALID", Message: fmt.Sprintf(format, args...)})
}

func (p *problems) address(field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.add(field, "must be host:port, such as :8080")
	}
}

func (p *problems) positive(field string, d time.Duration) {
	if d <= 0 {
		p.add(field, "must be positive")
	}
}

func (p *problems) httpURL(field, raw string) {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		p.add(field, "must be an http or https URL")
	}
}

func at(list string, i int) string { return fmt.Sprintf("%s[%d]", list, i) }

// Validate reports every invalid setting at once, as a *veto.Error. That
// includes those that mast could run with while something the operator asked
// for is quietly off, such as a key that no request can match.
func (c Config) Validate() error {
	var p problems
	if c.Database.URL == "" {
		p.add("database.url", "is required")
	}
	c.validateApps(&p)
	c.validateAuth(&p)
	c.validateNATS(&p)
	if c.Archive.Enabled {
		c.Archive.validate(&p)
	}
	p.positive("webhooks.lifetime", c.Webhooks.Lifetime)
	p.positive("webhooks.timeout", c.Webhooks.Timeout)
	p.positive("rollup.every", c.Rollup.Every)
	p.positive("rollup.day_every", c.Rollup.DayEvery)
	if c.Retention.Instances < time.Minute {
		p.add("retention.instances", "must be at least 1m: backends report about that often")
	}
	p.positive("retention.rejected_events", c.Retention.RejectedEvents)
	if c.Limits.IngestPerWindow < 0 {
		p.add("limits.ingest_per_window", "must not be negative; 0 sets no limit")
	}
	if c.Limits.IngestPerWindow > 0 {
		p.positive("limits.window", c.Limits.Window)
	}
	if most := (ordo.Layout{}).MaxNode(); c.NodeID < 0 || c.NodeID > most {
		p.add("node_id", "must be 0 to %d, and different on each replica", most)
	}
	p.address("http.addr", c.HTTP.Addr)
	p.address("grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		p.address("internal.addr", c.Internal.Addr)
	}
	if err := (trans.CORSConfig{AllowedOrigins: c.HTTP.CORSOrigins}).Validate(); err != nil {
		p.add("http.cors_origins", "%s", err)
	}
	if len(p.list) > 0 {
		return &veto.Error{Violations: p.list}
	}
	return nil
}

func (c Config) validateApps(p *problems) {
	if len(c.Apps) == 0 {
		p.add("apps", "must list at least one app")
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for i, a := range c.Apps {
		field := at("apps", i)
		switch {
		case !appPattern.MatchString(a.ID):
			p.add(field+".id", "must be 1 to 64 letters, digits and ._-")
		case seen[a.ID]:
			p.add(field+".id", "is listed twice")
		}
		seen[a.ID] = true
		for j, k := range a.Keys {
			switch {
			case !strings.HasPrefix(k, "mk_"):
				p.add(at(field+".keys", j), "must be an app key, mk_; mast key makes one")
			case keys[k]:
				p.add(at(field+".keys", j), "is used twice")
			}
			keys[k] = true
		}
		if a.Webhook == nil {
			continue
		}
		p.httpURL(field+".webhook.url", a.Webhook.URL)
		if _, err := hail.ParseSecret(a.Webhook.Secret); err != nil {
			p.add(field+".webhook.secret", "must be a webhook secret, whsec_ and base64 of at least %d bytes", hail.MinSecretLen)
		}
		for j, pattern := range a.Webhook.Events {
			if !slices.ContainsFunc(event.Types, func(t event.Type) bool { return t.Matches(pattern) }) {
				p.add(at(field+".webhook.events", j), "matches no event type")
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Operators)) {
		switch k := c.Operators[name]; {
		case !strings.HasPrefix(k, "mo_"):
			p.add("operators."+name, "must be an operator key, mo_; mast key -operator makes one")
		case keys[k]:
			p.add("operators."+name, "is used twice")
		default:
			keys[k] = true
		}
	}
}

func (c Config) validateAuth(p *problems) {
	a := c.Auth
	if a.Issuer == "" {
		if a.ConsoleApp != "" || a.JWKSURL != "" || len(a.GatewaySecrets) > 0 {
			p.add("auth.issuer", "is required with console_app, jwks_url or gateway_secrets")
		}
		return
	}
	p.httpURL("auth.issuer", a.Issuer)
	if a.JWKSURL != "" {
		p.httpURL("auth.jwks_url", a.JWKSURL)
	}
	if a.Leeway < 0 {
		p.add("auth.leeway", "must not be negative")
	}
	for i, s := range a.GatewaySecrets {
		// Base64, standard or URL-safe, padded or not, as ward's sdk reads it.
		s = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(strings.TrimSpace(s), "="))
		if b, err := base64.RawStdEncoding.DecodeString(s); err != nil || len(b) < pass.MinSecretSize {
			p.add(at("auth.gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
}

func (c Config) validateNATS(p *problems) {
	if (c.Events.Enabled || len(c.Platform) > 0) && c.NATS.URL == "" {
		p.add("nats.url", "is required with events.enabled and platform")
	}
	if e := c.Events; e.Enabled {
		if e.Stream == "" {
			p.add("events.stream", "is required")
		}
		if e.SubjectPrefix == "" {
			p.add("events.subject_prefix", "is required")
		}
		if e.Concurrency <= 0 {
			p.add("events.concurrency", "must be positive")
		}
		p.positive("events.max_age", e.MaxAge)
		p.positive("events.interval", e.Interval)
		p.positive("events.retention", e.Retention)
	}
	seen := map[[2]string]bool{}
	for i, src := range c.Platform {
		field := at("platform", i)
		if !slices.Contains(platform.Sources(), src.Name) {
			p.add(field+".name", "must be one of %s", strings.Join(platform.Sources(), ", "))
		}
		if src.Stream == "" {
			p.add(field+".stream", "is required")
		}
		if src.Env != "" && flagdomain.ValidateEnv(src.Env) != nil {
			p.add(field+".env", "must be an environment: lowercase letters, digits, - and _")
		}
		if src.Concurrency < 0 {
			p.add(field+".concurrency", "must not be negative")
		}
		// Two readers of a stream would share its events out between them.
		if at := [2]string{src.Name, src.Stream}; seen[at] {
			p.add(field, "reads the same stream as another")
		} else {
			seen[at] = true
		}
	}
}

func (a ArchiveConfig) validate(p *problems) {
	p.positive("archive.every", a.Every)
	p.positive("archive.hot_max_age", a.HotMaxAge)
	if a.BatchSize <= 0 {
		p.add("archive.batch_size", "must be positive")
	}
	switch {
	case a.Dir != "" && a.Silo != (SiloArchiveConfig{}):
		p.add("archive.dir", "cannot be set with archive.silo")
	case a.Dir != "":
	case a.Silo.Bucket == "":
		p.add("archive", "needs dir or silo.bucket")
	default:
		if a.Silo.AccessKeyID == "" {
			p.add("archive.silo.access_key_id", "is required")
		}
		if a.Silo.SecretAccessKey == "" {
			p.add("archive.silo.secret_access_key", "is required")
		}
	}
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

// WatchConfig loads Config from defaults, the TOML file and the MAST_ variables
// that lookup finds, the environment when nil, and watches for changes.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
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
	sources = append(sources, conf.Lookup("MAST", lookup))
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
