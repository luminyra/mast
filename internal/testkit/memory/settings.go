package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/luminyra/mast/internal/application/settings"
)

var _ settings.Store = (*Settings)(nil)

// Settings is a settings.Store in memory. Its Tx does not roll back.
type Settings struct {
	// Used are the apps that something is stored of.
	Used map[string]bool

	mu       sync.Mutex
	revision int64
	all      settings.Everything
}

// NewSettings returns an empty store.
func NewSettings() *Settings { return &Settings{Used: map[string]bool{}, revision: 1} }

func (m *Settings) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (m *Settings) Touch(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revision++
	return m.revision, nil
}

func (m *Settings) SettingsRevision(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revision, nil
}

func (m *Settings) Everything(context.Context) (settings.Everything, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return settings.Everything{Apps: slices.Clone(m.all.Apps), Keys: slices.Clone(m.all.Keys), Webhooks: slices.Clone(m.all.Webhooks)}, nil
}

func (m *Settings) Apps(ctx context.Context) ([]settings.App, error) {
	all, err := m.Everything(ctx)
	return all.Apps, err
}

// find returns the first of list that is what ok says.
func find[T any](m *Settings, list *[]T, ok func(T) bool) (out T, there bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(*list, ok); i >= 0 {
		return (*list)[i], true
	}
	return out, false
}

// put replaces the one of list that is what same says with x, or adds x.
func put[T any](m *Settings, list *[]T, x T, same func(T) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*list = append(slices.DeleteFunc(slices.Clone(*list), same), x)
}

func drop[T any](m *Settings, list *[]T, same func(T) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*list = slices.DeleteFunc(slices.Clone(*list), same)
}

func appIs(id string) func(settings.App) bool {
	return func(a settings.App) bool { return a.ID == id }
}

func hookOf(app string) func(settings.Webhook) bool {
	return func(w settings.Webhook) bool { return w.App == app }
}

func (m *Settings) App(_ context.Context, id string) (settings.App, bool, error) {
	a, ok := find(m, &m.all.Apps, appIs(id))
	return a, ok, nil
}

func (m *Settings) AddApp(ctx context.Context, a settings.App) error { return m.SaveApp(ctx, a) }

func (m *Settings) SaveApp(_ context.Context, a settings.App) error {
	put(m, &m.all.Apps, a, appIs(a.ID))
	m.mu.Lock()
	defer m.mu.Unlock()
	slices.SortFunc(m.all.Apps, func(a, b settings.App) int { return cmp.Compare(a.ID, b.ID) })
	return nil
}

func (m *Settings) DeleteApp(_ context.Context, id string) error {
	drop(m, &m.all.Apps, appIs(id))
	drop(m, &m.all.Keys, func(k settings.Key) bool { return k.App == id })
	drop(m, &m.all.Webhooks, hookOf(id))
	return nil
}

func (m *Settings) AppUsed(_ context.Context, id string) (bool, error) { return m.Used[id], nil }

func (m *Settings) Keys(ctx context.Context, app string) ([]settings.Key, error) {
	all, err := m.Everything(ctx)
	return slices.DeleteFunc(all.Keys, func(k settings.Key) bool { return k.App != app }), err
}

func (m *Settings) AddKey(_ context.Context, k settings.Key) (bool, error) {
	if _, there := find(m, &m.all.Keys, func(x settings.Key) bool { return x.Digest == k.Digest }); there {
		return false, nil
	}
	put(m, &m.all.Keys, k, func(settings.Key) bool { return false })
	return true, nil
}

func (m *Settings) DeleteKey(_ context.Context, app, id string) (settings.Key, bool, error) {
	same := func(k settings.Key) bool { return k.App == app && k.ID == id }
	k, there := find(m, &m.all.Keys, same)
	drop(m, &m.all.Keys, same)
	return k, there, nil
}

func (m *Settings) Webhook(_ context.Context, app string) (settings.Webhook, bool, error) {
	w, ok := find(m, &m.all.Webhooks, hookOf(app))
	return w, ok, nil
}

func (m *Settings) SaveWebhook(_ context.Context, w settings.Webhook) error {
	put(m, &m.all.Webhooks, w, hookOf(w.App))
	return nil
}

func (m *Settings) DeleteWebhook(_ context.Context, app string) error {
	drop(m, &m.all.Webhooks, hookOf(app))
	return nil
}
