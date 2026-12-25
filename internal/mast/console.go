package mast

import (
	"maps"
	"net/url"
	"slices"

	"github.com/luminyra/mast/internal/port/console"
)

// consoleSettings describes how the service is set up for app, without
// secrets: a webhook's URL is cut to its host, since some carry a token.
func (c Config) consoleSettings(app string) console.Settings {
	out := console.Settings{
		Stream: console.Stream{
			Enabled:       c.Events.Enabled,
			Name:          c.Events.Stream,
			SubjectPrefix: c.Events.SubjectPrefix,
		},
		Platforms: make([]console.Platform, 0, len(c.Platform)),
		Archive: console.Archive{
			Enabled:   c.Archive.Enabled,
			Kind:      "bucket",
			Location:  c.Archive.Silo.Bucket,
			Every:     c.Archive.Every.String(),
			HotMaxAge: c.Archive.HotMaxAge.String(),
		},
		Rollup: console.Rollup{Every: c.Rollup.Every.String(), DayEvery: c.Rollup.DayEvery.String()},
		Limits: console.Limits{IngestPerWindow: c.Limits.IngestPerWindow, UsersPerWindow: c.Limits.UsersPerWindow, VisitorsPerWindow: c.Limits.VisitorsPerWindow, ClientPerWindow: c.Limits.ClientPerWindow, Window: c.Limits.Window.String()},
	}
	if c.Archive.Dir != "" {
		out.Archive.Kind, out.Archive.Location = "dir", c.Archive.Dir
	}
	for _, p := range c.Platform {
		out.Platforms = append(out.Platforms, console.Platform{Name: p.Name, Stream: p.Stream, SubjectPrefix: p.SubjectPrefix, Env: p.Env})
	}
	for _, a := range c.Apps {
		if a.ID != app {
			continue
		}
		out.Keys = a.consoleKeys()
		if a.Webhook == nil || a.Webhook.URL == "" {
			continue
		}
		_, usable := c.WebhookEndpoints()[app]
		out.Webhook = &console.Webhook{Events: a.Webhook.Events, Usable: usable}
		if u, err := url.Parse(a.Webhook.URL); err == nil {
			out.Webhook.Host = u.Host
		}
	}
	return out
}

// consoleKeys lists the app's keys, those that may publish first.
func (a App) consoleKeys() []console.Key {
	out := make([]console.Key, 0, len(a.Keys))
	add := func(kind, env string, keys []string) {
		for _, k := range keys {
			key := console.Key{Kind: kind, Env: env}
			// The end of a key that somebody made up would tell much of it.
			if len(k) >= 32 {
				key.End = k[len(k)-4:]
			}
			out = append(out, key)
		}
	}
	add("publish", "", a.Keys)
	for _, env := range slices.Sorted(maps.Keys(a.ReadKeys)) {
		add("read", env, a.ReadKeys[env])
	}
	return out
}
