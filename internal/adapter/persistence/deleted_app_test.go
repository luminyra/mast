//go:build integration

package persistence_test

import (
	"testing"
	"time"

	"github.com/luminyra/cask"
)

// Everything of an app that mast does not serve any more goes, whichever table it
// is in; an app that is served keeps all.
func TestEmptyApp(t *testing.T) {
	w := newWorld(t, nil)
	ctx := t.Context()
	w.live(t, time.Now().Add(-time.Hour))
	tables, err := w.db.List[string](ctx, `SELECT table_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name = 'app_id' AND table_name NOT IN ('apps', 'app_keys', 'app_webhooks')`, cask.Args{})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables { // what the test does not make by itself
		if n := w.of(t, table); n == 0 {
			t.Logf("nothing in %s", table)
		}
	}
	if w.of(t, "events") == 0 || w.of(t, "experiments") == 0 || w.of(t, "identity_aliases") == 0 {
		t.Fatal("there is nothing to delete")
	}
	if _, err := w.db.Exec(ctx, "INSERT INTO apps (app_id, revision, created_at, updated_at) VALUES (@app, 1, now(), now())", cask.Args{"app": app}); err != nil {
		t.Fatal(err)
	}
	before := w.of(t, "events")
	if err := w.svc.EmptyApp(ctx, app); err != nil || w.of(t, "events") != before {
		t.Fatalf("an app that is served: %v, %d events of %d", err, w.of(t, "events"), before)
	}
	if _, err := w.db.Exec(ctx, "DELETE FROM apps WHERE app_id = @app", cask.Args{"app": app}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := w.svc.EmptyApp(ctx, app); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range tables {
		if n := w.of(t, table); n != 0 {
			t.Errorf("%d rows of %s are left", n, table)
		}
	}
}

// of counts the rows of app in table.
func (w *world) of(t *testing.T, table string) int {
	t.Helper()
	n, err := w.db.Get[int](t.Context(), "SELECT count(*) FROM "+table+" WHERE app_id = @app", cask.Args{"app": app})
	if err != nil {
		t.Fatal(err)
	}
	return n
}
