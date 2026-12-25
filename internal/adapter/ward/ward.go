// Package ward asks ward about its apps.
package ward

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/luminyra/mast/internal/application/settings"
	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/leavers"
)

const timeout = 5 * time.Second

// Client asks the ward that serves HTTP at URL.
type Client struct {
	URL string
	// HTTP is for a ward behind mutual TLS. Nil is http.DefaultClient.
	HTTP *http.Client
}

var _ settings.Ward = Client{}

// HasApp reports whether ward has an app.
func (c Client) HasApp(ctx context.Context, app string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	found, err := wardsdk.AppProfiles(ctx, c.HTTP, c.URL, app)
	_, ok := found[app]
	return ok, err
}

// CheckKey reports whether key is one of the secret keys of app.
func (c Client) CheckKey(ctx context.Context, app, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*timeout)
	defer cancel()
	err := leavers.Checker{Ward: c.URL, App: app, Key: key, Client: c.HTTP}.Confirm(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, nil
	}
	return err == nil, err
}
