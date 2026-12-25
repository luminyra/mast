package mast

import (
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/mast/event"
	appevents "github.com/luminyra/mast/internal/application/events"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
	"github.com/luminyra/mast/internal/port/platform"
	"github.com/luminyra/ordo"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans"
	"github.com/luminyra/veto"
)

var appPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// readKeyPattern takes what mast key -read-only makes. Keys this long are also
// found and hidden in the events of apps.
var readKeyPattern = regexp.MustCompile(`^mr_[A-Za-z0-9_-]{32,}$`)

func at(list string, i int) string { return list + "[" + strconv.Itoa(i) + "]" }

func address(p *veto.Collector, field, addr string) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		p.Addf(field, "must be host:port, such as :8080")
	}
}

func positive(p *veto.Collector, field string, d time.Duration) {
	if d <= 0 {
		p.Addf(field, "must be positive")
	}
}

// httpURL also takes http, which services inside one network use.
func httpURL(p *veto.Collector, field, raw string) {
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		p.Addf(field, "must be an http or https URL")
	}
}

// Validate reports every invalid setting at once, as a *veto.Error. That
// includes those that mast could run with while something the operator asked
// for is quietly off, such as a key that no request can match. The sections
// check themselves, in methods that conf does not call a second time; the
// rest relates one to another.
func (c Config) Validate() error {
	var p veto.Collector
	if c.Database.URL == "" {
		p.Addf("database.url", "is required")
	}
	c.validateKeys(&p)
	p.Check("auth", c.Auth.validate())
	if c.Ward.Origin != "" {
		httpURL(&p, "ward.origin", c.Ward.Origin)
		if u, err := url.Parse(c.Ward.Origin); err == nil && u.Scheme == "http" && !c.Auth.JWKS.AllowHTTP && !veto.Loopback(u.Hostname()) {
			p.Addf("ward.origin", "must be https, since the secret keys are sent there, or set auth.jwks.allow_http")
		}
	}
	for _, app := range slices.Sorted(maps.Keys(c.Ward.SecretKeys)) {
		if !slices.Contains(c.AppIDs(), app) {
			p.Addf("ward.secret_keys."+app, "names no app in apps")
		} else if !strings.HasPrefix(c.Ward.SecretKeys[app], "sk_") {
			p.Addf("ward.secret_keys."+app, "must be a secret key that ward issued, sk_")
		}
	}
	if c.Events.Enabled || len(c.Platform) > 0 {
		if c.NATS.URL == "" {
			p.Addf("nats.url", "is required with events.enabled and platform")
		}
		p.Check("nats.url", dovenats.CheckURL(c.NATS.URL))
	}
	p.Check("events", c.Events.validate())
	validatePlatform(&p, c.Platform)
	p.Check("archive", c.Archive.validate())
	positive(&p, "webhooks.lifetime", c.Webhooks.Lifetime)
	positive(&p, "webhooks.timeout", c.Webhooks.Timeout)
	positive(&p, "rollup.every", c.Rollup.Every)
	positive(&p, "rollup.day_every", c.Rollup.DayEvery)
	if c.Archive.Enabled && max(c.Rollup.Every, c.Rollup.DayEvery) > 24*time.Hour {
		p.Addf("rollup", "every and day_every must be a day at most with archive.enabled, which waits for them")
	}
	p.Check("retention", c.Retention.validate())
	p.Check("limits", c.Limits.validate())
	if most := (ordo.Layout{}).MaxNode(); c.NodeID < 0 || c.NodeID > most {
		p.Addf("node_id", "must be 0 to %d, and different on each replica", most)
	}
	address(&p, "http.addr", c.HTTP.Addr)
	p.Check("http.cors_origins", trans.CORSConfig{AllowedOrigins: c.HTTP.CORSOrigins}.Validate())
	address(&p, "grpc.addr", c.GRPC.Addr)
	if !c.Internal.Disabled {
		address(&p, "internal.addr", c.Internal.Addr)
	}
	return p.Err()
}

// validateKeys checks the apps and the operators, whose keys must all differ.
func (c Config) validateKeys(p *veto.Collector) {
	if len(c.Apps) == 0 {
		p.Addf("apps", "must list at least one app")
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for i, a := range c.Apps {
		field := at("apps", i)
		p.Check(field, a.validate())
		if seen[a.ID] {
			p.Addf(field+".id", "is listed twice")
		}
		seen[a.ID] = true
		unique := func(field string, list []string) {
			for j, k := range list {
				if keys[k] {
					p.Addf(at(field, j), "is used twice")
				}
				keys[k] = true
			}
		}
		unique(field+".keys", a.Keys)
		for _, env := range slices.Sorted(maps.Keys(a.ReadKeys)) {
			if flagdomain.ValidateEnv(env) == nil { // the app is refused otherwise
				unique(field+".read_keys."+env, a.ReadKeys[env])
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Operators)) {
		k := c.Operators[name]
		if !strings.HasPrefix(k, "mo_") {
			p.Addf("operators."+name, "must be an operator key, mo_; mast key -operator makes one")
		} else if keys[k] {
			p.Addf("operators."+name, "is used twice")
		}
		keys[k] = true
	}
}

func (a App) validate() error {
	var p veto.Collector
	if !appPattern.MatchString(a.ID) {
		p.Addf("id", "must be 1 to 64 letters, digits and ._-")
	}
	for i, k := range a.Keys {
		if !strings.HasPrefix(k, "mk_") {
			p.Addf(at("keys", i), "must be an app key, mk_; mast key makes one")
		}
	}
	for _, env := range slices.Sorted(maps.Keys(a.ReadKeys)) {
		if flagdomain.ValidateEnv(env) != nil {
			// The name is not told: it may be a key in the wrong place.
			p.Addf("read_keys", "must be by environment, read_keys.<env>, each of 1 to 64 lowercase letters, digits, - and _")
			continue
		}
		for i, k := range a.ReadKeys[env] {
			if !readKeyPattern.MatchString(k) {
				p.Addf(at("read_keys."+env, i), "must be a read-only key, mr_ and at least 32 letters, digits, - and _; mast key -read-only makes one")
			}
		}
	}
	if a.Webhook != nil {
		p.Check("webhook", a.Webhook.validate())
	}
	return p.Err()
}

func (w Webhook) validate() error {
	var p veto.Collector
	httpURL(&p, "url", w.URL)
	if _, err := hail.ParseSecret(w.Secret); err != nil {
		p.Addf("secret", "must be a webhook secret, whsec_ and base64 of at least %d bytes", hail.MinSecretLen)
	}
	for i, pattern := range w.Events {
		if !slices.ContainsFunc(event.Types, func(t event.Type) bool { return t.Matches(pattern) }) {
			p.Addf(at("events", i), "matches no event type")
		}
	}
	return p.Err()
}

func (a Auth) validate() error {
	var p veto.Collector
	if a.Issuer == "" {
		if a.ConsoleApp != "" || a.JWKSURL != "" || len(a.GatewaySecrets) > 0 {
			p.Addf("issuer", "is required with console_app, jwks_url or gateway_secrets")
		}
		return p.Err()
	}
	httpURL(&p, "issuer", a.Issuer)
	if a.JWKSURL != "" {
		httpURL(&p, "jwks_url", a.JWKSURL)
	}
	if a.Leeway < 0 {
		p.Addf("leeway", "must not be negative")
	}
	for i, s := range a.GatewaySecrets {
		if b, err := box.DecodeBase64(s); err != nil || len(b) < pass.MinSecretSize {
			p.Addf(at("gateway_secrets", i), "must be base64 of at least %d bytes", pass.MinSecretSize)
		}
	}
	for _, l := range a.roleLists() {
		for i, r := range l.roles {
			if r == "" || strings.TrimSpace(r) != r {
				p.Addf(at(l.field, i), "must name a role, without space around it")
			}
		}
	}
	if a.ConsoleApp != "" && len(a.ViewerRoles)+len(a.EditorRoles)+len(a.PublisherRoles) == 0 {
		p.Addf("publisher_roles", "must name a role, or viewer_roles or editor_roles must, or nobody could use the console")
	}
	return p.Err()
}

// roleList is a setting that names roles of the console's app.
type roleList struct {
	field string
	roles []string
}

func (a Auth) roleLists() []roleList {
	return []roleList{{"viewer_roles", a.ViewerRoles}, {"editor_roles", a.EditorRoles}, {"publisher_roles", a.PublisherRoles}}
}

func (e EventsConfig) validate() error {
	if !e.Enabled {
		return nil
	}
	var p veto.Collector
	if e.Stream == "" {
		p.Addf("stream", "is required")
	}
	if e.SubjectPrefix == "" {
		p.Addf("subject_prefix", "is required")
	}
	if e.Concurrency <= 0 {
		p.Addf("concurrency", "must be positive")
	}
	positive(&p, "max_age", e.MaxAge)
	positive(&p, "interval", e.Interval)
	positive(&p, "retention", e.Retention)
	return p.Err()
}

func validatePlatform(p *veto.Collector, sources []platform.SourceConfig) {
	seen := map[[2]string]bool{}
	for i, src := range sources {
		field := at("platform", i)
		if !slices.Contains(platform.Sources(), src.Name) {
			p.Addf(field+".name", "must be one of %s", strings.Join(platform.Sources(), ", "))
		}
		if src.Stream == "" {
			p.Addf(field+".stream", "is required")
		}
		if src.Env != "" && flagdomain.ValidateEnv(src.Env) != nil {
			p.Addf(field+".env", "must be an environment: lowercase letters, digits, - and _")
		}
		if src.Concurrency < 0 {
			p.Addf(field+".concurrency", "must not be negative")
		}
		// Two readers of a stream would share its events out between them.
		key := [2]string{src.Name, src.Stream}
		if seen[key] {
			p.Addf(field, "reads the same stream as another")
		}
		seen[key] = true
	}
}

func (a ArchiveConfig) validate() error {
	if !a.Enabled {
		return nil
	}
	var p veto.Collector
	positive(&p, "every", a.Every)
	positive(&p, "hot_max_age", a.HotMaxAge)
	positive(&p, "erase_every", a.EraseEvery)
	if a.BatchSize <= 0 {
		p.Addf("batch_size", "must be positive")
	}
	switch {
	case a.Dir != "" && a.Silo != (SiloArchiveConfig{}):
		p.Addf("dir", "cannot be set with archive.silo")
	case a.Dir != "":
	case a.Silo.Bucket == "":
		p.Addf("", "needs dir or silo.bucket")
	default:
		if a.Silo.AccessKeyID == "" {
			p.Addf("silo.access_key_id", "is required")
		}
		if a.Silo.SecretAccessKey == "" {
			p.Addf("silo.secret_access_key", "is required")
		}
	}
	return p.Err()
}

func (r RetentionConfig) validate() error {
	var p veto.Collector
	if r.Instances < time.Minute {
		p.Addf("instances", "must be at least 1m: backends report about that often")
	}
	positive(&p, "rejected_events", r.RejectedEvents)
	return p.Err()
}

func (l LimitsConfig) validate() error {
	var p veto.Collector
	if l.IngestPerWindow < 0 {
		p.Addf("ingest_per_window", "must not be negative; 0 sets no limit")
	}
	for _, f := range []struct {
		name  string
		value int
	}{{"users_per_window", l.UsersPerWindow}, {"visitors_per_window", l.VisitorsPerWindow}, {"client_per_window", l.ClientPerWindow}} {
		if f.value != 0 && f.value < appevents.MaxBatchSize {
			p.Addf(f.name, "must be at least %d, the events of one request, which would never be taken; 0 sets no limit", appevents.MaxBatchSize)
		}
	}
	if max(l.IngestPerWindow, l.UsersPerWindow, l.VisitorsPerWindow, l.ClientPerWindow) > 0 {
		positive(&p, "window", l.Window)
	}
	return p.Err()
}
