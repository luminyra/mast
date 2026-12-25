// Package mast assembles and runs the mast process: configuration, adapters,
// gRPC/HTTP/edge listeners, outbox relay, webhook dispatcher, metric rollups,
// cold archival, and Luminyra platform NATS event consumers.
package mast

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"syscall"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/srv"
)

// Config holds the full mast service configuration.
type Config struct {
	// Secrets are the keys that seal what mast keeps of others' secrets.
	Secrets   safe.Config             `toml:"secrets" env:"SECRETS" reload:"restart"`
	Operators map[string]string       `toml:"operators" secret:"true" reload:"restart"`
	Auth      Auth                    `toml:"auth" env:"AUTH" reload:"restart"`
	Ward      Ward                    `toml:"ward" env:"WARD" reload:"restart"`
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

// Scheme starts mast's sealed values: "menc1:<key ID>:<base64url>", the text
// form of seal/safe under mast's own label.
const Scheme = "menc1"

// keyring returns the keys of [secrets].
func (c Config) keyring() (*safe.Keyring, error) {
	keys, err := c.Secrets.Keyring()
	if err != nil {
		return nil, fmt.Errorf("secrets.%w", err)
	}
	return keys.WithScheme(Scheme), nil
}

// Auth configures ward JWT verification and optional quay gateway pass headers.
type Auth struct {
	Issuer         string          `toml:"issuer" env:"ISSUER"`
	JWKSURL        string          `toml:"jwks_url" env:"JWKS_URL"`
	JWKS           seal.JWKSConfig `toml:"jwks" env:"JWKS"`
	Leeway         time.Duration   `toml:"leeway" env:"LEEWAY"`
	GatewaySecrets []string        `toml:"gateway_secrets" secret:"true"`
	// ConsoleApp is the ID of the ward app that the web console signs in
	// to. Its users' roles below count in every app that mast serves; those of
	// other apps do not count. Empty leaves the console without a sign-in.
	ConsoleApp string `toml:"console_app" env:"CONSOLE_APP"`
	// ViewerRoles, EditorRoles and PublisherRoles are the roles in that app
	// that make somebody a viewer, an editor or a publisher in mast; the
	// strongest counts. Where other services share the app, list only names
	// that are mast's own: their publishers would be mast's too.
	ViewerRoles    []string `toml:"viewer_roles" env:"VIEWER_ROLES" default:"mast.viewer,viewer"`
	EditorRoles    []string `toml:"editor_roles" env:"EDITOR_ROLES" default:"mast.editor,editor"`
	PublisherRoles []string `toml:"publisher_roles" env:"PUBLISHER_ROLES" default:"mast.publisher,publisher,admin,operator"`
	// SettingsRoles are the roles in that app of people who may set up which
	// apps mast serves, with their keys and webhooks. A publisher may not
	// without one, and who has one alone may look at everything besides.
	SettingsRoles []string `toml:"settings_roles" env:"SETTINGS_ROLES" default:"mast.settings"`
}

// Ward is where mast asks ward whether it has an app that is added, and "mast
// user delete" who was deleted, with the app's key.
type Ward struct {
	// Origin is ward's HTTP address, such as inside the cluster. Empty means
	// auth.issuer.
	Origin string `toml:"origin" env:"ORIGIN"`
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
	Lifetime time.Duration `toml:"lifetime" env:"LIFETIME" default:"24h"`
	Timeout  time.Duration `toml:"timeout" env:"TIMEOUT" default:"10s"`
	// AllowNetworks are the internal networks that the apps' webhooks may
	// reach, such as 10.1.2.3/32. The console cannot change it.
	AllowNetworks []netip.Prefix `toml:"allow_networks" env:"ALLOW_NETWORKS"`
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
	// EraseEvery is how often deleted users are taken out of the archive, all
	// that there are by then: it reads every object of their app.
	EraseEvery time.Duration `toml:"erase_every" env:"ERASE_EVERY" default:"24h"`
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

// LimitsConfig caps event ingest throughput.
type LimitsConfig struct {
	// IngestPerWindow is how many events an app's backends may report.
	IngestPerWindow int `toml:"ingest_per_window" env:"INGEST_PER_WINDOW" default:"10000"`
	// UsersPerWindow is how many all users of an app may report together
	// with their access tokens, and VisitorsPerWindow all without one.
	UsersPerWindow    int `toml:"users_per_window" env:"USERS_PER_WINDOW" default:"10000"`
	VisitorsPerWindow int `toml:"visitors_per_window" env:"VISITORS_PER_WINDOW" default:"10000"`
	// ClientPerWindow is how many one user may report with their access
	// token, or one address without any.
	ClientPerWindow int           `toml:"client_per_window" env:"CLIENT_PER_WINDOW" default:"1000"`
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

// defaultConfig is the file that mast reads when neither -config nor
// MAST_CONFIG is there. Empty, they name none.
const defaultConfig = "deploy/mast.toml"

// Program returns how mast loads its configuration: from the file that
// -config or MAST_CONFIG names, then the MAST_ variables that lookup finds,
// the environment when nil.
func Program(lookup func(string) (string, bool), out io.Writer) conf.Program {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	return conf.Program{Name: "mast", Decode: decode, Keys: "toml", Env: true, Output: out, Lookup: func(key string) (string, bool) {
		value, ok := lookup(key)
		if !ok && key == "MAST_CONFIG" {
			return defaultConfig, true
		}
		return value, ok
	}}
}

// misplacedKey finds the keys of mast in an error.
var misplacedKey = regexp.MustCompile(`\b(m[kor]_)[A-Za-z0-9_-]{12,}`)

// errMoved is for a configuration from before the apps were in the database.
var errMoved = errors.New("the apps, with their keys and webhooks, and ward.secret_keys are in the database now: move them there with mast import, and use a file without them")

func holdsMoved(data []byte) bool {
	var file map[string]any
	if toml.Unmarshal(data, &file) != nil {
		return false
	}
	ward, _ := file["ward"].(map[string]any)
	return file["apps"] != nil || ward["secret_keys"] != nil
}

// decode is toml.Unmarshal, whose errors name the setting they are about: with
// a key where a name belongs, that is the key.
func decode(data []byte, v any) error {
	err := toml.Unmarshal(data, v)
	if err != nil && holdsMoved(data) {
		return errMoved
	}
	if err != nil && misplacedKey.MatchString(err.Error()) {
		return errors.New(misplacedKey.ReplaceAllString(err.Error(), "$1…"))
	}
	return err
}

// Load reads and validates Config once, for mast check.
func Load(args []string, lookup func(string) (string, bool), out io.Writer) (Config, error) {
	cfg, err := Program(lookup, out).Load[Config](args)
	return cfg, srv.UsageError(err)
}

// WatchConfig loads Config as Load does and watches it, so that a change is
// reported as waiting for a restart.
func WatchConfig(args []string, lookup func(string) (string, bool), out io.Writer) (*conf.Live[Config], error) {
	live, err := Program(lookup, out).Watch[Config](args, conf.Signal(syscall.SIGHUP))
	return live, srv.UsageError(err)
}
