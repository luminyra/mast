package console_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/luminyra/mast/internal/port/console"
	"github.com/luminyra/mast/internal/port/rpc"
)

func get(t *testing.T, h http.Handler, path, token string, into any) int {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if into != nil && w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatalf("GET %s: %v in %s", path, err, w.Body)
		}
	}
	return w.Code
}

func TestHandler(t *testing.T) {
	envs := func(context.Context, string) ([]string, error) { return []string{"canary", "prod", "Bad!"}, nil }
	h := &console.Handler{
		Auth:     rpc.NewAuth([]string{"shop", "blog"}, map[string][]string{"shop": {"mk_shop"}}, map[string]map[string][]string{"shop": {"prod": {"mr_shop"}}}, map[string]string{"ops": "mo_ops"}, nil),
		Login:    &console.Login{Issuer: "https://auth.example.com", ClientID: "console"},
		Settings: func(string) console.Settings { return console.Settings{} },
		Envs:     func(ctx context.Context, app string) ([]string, error) { return envs(ctx, app) },
		Logger:   slog.New(slog.DiscardHandler),
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	srv := h.Wrap(next)

	var login struct{ Ward *console.Login }
	if code := get(t, srv, "/v1/login", "", &login); code != http.StatusOK || login.Ward == nil || login.Ward.ClientID != "console" {
		t.Errorf("login = %d, %+v", code, login.Ward)
	}
	if code := get(t, srv, "/v1/me", "", nil); code != http.StatusUnauthorized {
		t.Errorf("me without a token = %d, want 401", code)
	}
	var me console.Me
	if code := get(t, srv, "/v1/me", "mo_ops", &me); code != http.StatusOK || me.Role != "publisher" || !slices.Equal(me.Apps, []string{"shop", "blog"}) {
		t.Errorf("me = %d, %+v", code, me)
	}
	var settings console.Settings
	if code := get(t, srv, "/v1/apps/shop/settings", "mk_shop", &settings); code != http.StatusOK || !slices.Equal(settings.Envs, []string{"dev", "staging", "prod", "canary"}) {
		t.Errorf("settings = %d, envs %v", code, settings.Envs)
	}
	if code := get(t, srv, "/v1/apps/blog/settings", "mk_shop", nil); code != http.StatusForbidden {
		t.Errorf("another app's settings = %d, want 403", code)
	}
	for _, path := range []string{"/v1/me", "/v1/apps/shop/settings"} {
		if code := get(t, srv, path, "mr_shop", nil); code != http.StatusForbidden {
			t.Errorf("%s with a read-only key = %d, want 403", path, code)
		}
	}
	envs = func(context.Context, string) ([]string, error) { return nil, errors.New("database is down") }
	if code := get(t, srv, "/v1/apps/shop/settings", "mk_shop", nil); code != http.StatusInternalServerError {
		t.Errorf("settings without a database = %d, want 500", code)
	}
	if code := get(t, srv, "/v1/apps/shop/audit", "mk_shop", nil); code != http.StatusTeapot {
		t.Errorf("an RPC's path = %d, want it passed on", code)
	}
}

// An endpoint that does not say who may call it is refused to everybody, with
// an app in its path or without.
func TestUndeclaredRoutesAreRefused(t *testing.T) {
	for _, pattern := range []string{"GET /v1/new", "GET /v1/apps/{app_id}/new"} {
		console.Routes[pattern] = console.Route{}
		t.Cleanup(func() { delete(console.Routes, pattern) })
	}
	h := &console.Handler{
		Auth:   rpc.NewAuth([]string{"shop"}, map[string][]string{"shop": {"mk_shop"}}, map[string]map[string][]string{"shop": {"prod": {"mr_shop"}}}, map[string]string{"ops": "mo_ops"}, nil),
		Logger: slog.New(slog.DiscardHandler),
	}
	srv := h.Wrap(http.NotFoundHandler())
	for _, path := range []string{"/v1/new", "/v1/apps/shop/new"} {
		for token, want := range map[string]int{"": 401, "mo_ops": 403, "mk_shop": 403, "mr_shop": 403} {
			if code := get(t, srv, path, token, nil); code != want {
				t.Errorf("%s with %q = %d, want %d", path, token, code, want)
			}
		}
	}
}
