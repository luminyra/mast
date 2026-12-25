// Package static has apps that are served as a test says, without a store.
package static

import (
	"slices"

	"github.com/luminyra/mast/internal/application/settings"
)

// Apps are the apps that mast serves, and their keys.
type Apps struct {
	Served []string
	// Off are those of Served that are turned off.
	Off []string

	keys map[string]settings.Key
}

// New returns apps that are turned on.
func New(apps ...string) *Apps { return &Apps{Served: apps, keys: map[string]settings.Key{}} }

// Publish gives app a key to publish.
func (a *Apps) Publish(app, key string) *Apps {
	a.keys[settings.Digest(key)] = settings.Key{App: app, Kind: settings.Publish}
	return a
}

// Read gives app a key to read in env.
func (a *Apps) Read(app, env, key string) *Apps {
	a.keys[settings.Digest(key)] = settings.Key{App: app, Kind: settings.Read, Env: env}
	return a
}

// Revoke takes a key away.
func (a *Apps) Revoke(key string) { delete(a.keys, settings.Digest(key)) }

// App reports whether mast serves an app, and whether it is turned on.
func (a *Apps) App(id string) (on, served bool) {
	served = slices.Contains(a.Served, id)
	return served && !slices.Contains(a.Off, id), served
}

// IDs lists the apps.
func (a *Apps) IDs() []string { return a.Served }

// Key returns the key that has a digest.
func (a *Apps) Key(digest string) (settings.Key, bool) {
	k, ok := a.keys[digest]
	return k, ok
}
