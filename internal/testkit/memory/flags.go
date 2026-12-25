// Package memory keeps what mast stores in memory, for tests of what does
// not depend on PostgreSQL. The stores of internal/adapter/persistence have
// tests of their own.
package memory

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	appflags "github.com/luminyra/mast/internal/application/flags"
	flagdomain "github.com/luminyra/mast/internal/domain/flags"
)

var _ appflags.Store = (*Flags)(nil)

// Flags is an appflags.Store in memory. Its Tx does not roll back.
type Flags struct {
	mu        sync.Mutex
	drafts    map[string]flagdomain.Draft
	revision  int64
	releases  map[string][]flagdomain.Release
	instances map[string]flagdomain.InstanceStatus
	kills     map[string]map[string]bool
}

// NewFlags returns an empty store.
func NewFlags() *Flags {
	return &Flags{
		drafts:    map[string]flagdomain.Draft{},
		releases:  map[string][]flagdomain.Release{},
		instances: map[string]flagdomain.InstanceStatus{},
		kills:     map[string]map[string]bool{},
	}
}

func (m *Flags) Tx(ctx context.Context, _, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}

// ListEnvs returns the environments with a release or a draft.
func (m *Flags) ListEnvs(_ context.Context, app string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	envs := map[string]bool{}
	for _, r := range m.releases {
		for _, rel := range r {
			if rel.AppID == app {
				envs[rel.Env] = true
			}
		}
	}
	for _, d := range m.drafts {
		if d.AppID == app {
			envs[d.Env] = true
		}
	}
	return slices.Sorted(maps.Keys(envs)), nil
}

func (m *Flags) GetDraft(_ context.Context, app, env string) (flagdomain.Draft, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.drafts[app+":"+env]
	return d, ok, nil
}

func (m *Flags) SaveDraft(_ context.Context, d flagdomain.Draft) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revision++
	d.Revision = m.revision
	m.drafts[d.AppID+":"+d.Env] = d
	return d.Revision, nil
}

func (m *Flags) DeleteDraft(_ context.Context, app, env string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.drafts[app+":"+env]
	delete(m.drafts, app+":"+env)
	return ok, nil
}

func (m *Flags) Latest(_ context.Context, app, env string) (appflags.Latest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := appflags.Latest{Kills: slices.Sorted(maps.Keys(m.kills[app+":"+env]))}
	if l := m.releases[app+":"+env]; len(l) > 0 {
		out.Version = l[len(l)-1].Version
	}
	return out, nil
}

func (m *Flags) ReleasedFlags(ctx context.Context, app, env string, v int64) (map[string]bool, error) {
	r, _, err := m.GetRelease(ctx, app, env, v)
	out := map[string]bool{}
	for key, f := range r.Document.Flags {
		out[key] = f.Killed
	}
	return out, err
}

func (m *Flags) AddKill(_ context.Context, k appflags.Kill) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := k.AppID + ":" + k.Env
	if m.kills[key] == nil {
		m.kills[key] = map[string]bool{}
	}
	m.kills[key][k.Flag] = true
	return nil
}

func (m *Flags) DeleteKills(_ context.Context, app, env string, keys []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		delete(m.kills[app+":"+env], key)
	}
	return nil
}

func (m *Flags) GetRelease(_ context.Context, app, env string, v int64) (flagdomain.Release, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.releases[app+":"+env] {
		if r.Version == v {
			return r, true, nil
		}
	}
	return flagdomain.Release{}, false, nil
}

func (m *Flags) ListReleases(_ context.Context, app, env string, before int64, limit int) ([]flagdomain.Release, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.releases[app+":"+env]
	out := make([]flagdomain.Release, 0, min(len(l), limit))
	for i := len(l) - 1; i >= 0 && len(out) < limit; i-- {
		if l[i].Version < before {
			out = append(out, l[i])
		}
	}
	return out, nil
}

func (m *Flags) CreateRelease(_ context.Context, r flagdomain.Release) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releases[r.AppID+":"+r.Env] = append(m.releases[r.AppID+":"+r.Env], r)
	return nil
}

func (m *Flags) KilledWhenLastReleased(_ context.Context, app, env string, keys []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var killed []string
	for _, key := range keys {
		for _, r := range slices.Backward(m.releases[app+":"+env]) {
			if f, ok := r.Document.Flags[key]; ok {
				if f.Killed {
					killed = append(killed, key)
				}
				break
			}
		}
	}
	return killed, nil
}

func (m *Flags) UpsertInstance(_ context.Context, st flagdomain.InstanceStatus) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instances[st.AppID+":"+st.Env+":"+st.InstanceID] = st
	return nil
}

func (m *Flags) ListInstances(_ context.Context, app, env string, since time.Time) ([]flagdomain.InstanceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []flagdomain.InstanceStatus
	for _, st := range m.instances {
		if st.AppID == app && st.Env == env && !st.LastSeenAt.Before(since) {
			out = append(out, st)
		}
	}
	return out, nil
}

func (m *Flags) DeleteInstances(context.Context, time.Time) error { return nil }
