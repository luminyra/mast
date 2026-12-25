package mast

import "github.com/luminyra/mast/internal/port/console"

// consoleSettings describes how the service is set up, without secrets.
func (c Config) consoleSettings() console.Settings {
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
	return out
}
