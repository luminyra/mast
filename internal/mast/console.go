package mast

import (
	"net/url"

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
		Limits: console.Limits{IngestPerWindow: c.Limits.IngestPerWindow, Window: c.Limits.Window.String()},
	}
	if c.Archive.Dir != "" {
		out.Archive.Kind, out.Archive.Location = "dir", c.Archive.Dir
	}
	for _, p := range c.Platform {
		out.Platforms = append(out.Platforms, console.Platform{Name: p.Name, Stream: p.Stream, SubjectPrefix: p.SubjectPrefix, Env: p.Env})
	}
	for _, a := range c.Apps {
		if a.ID != app || a.Webhook == nil || a.Webhook.URL == "" {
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
