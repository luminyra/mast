package mast

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Warnings are settings that mast runs with, though they are hardly what was
// meant. It asks ward whether the console's app exists, with a request that
// carries that ID alone and changes nothing.
func (c Config) Warnings(ctx context.Context) []string {
	app := c.Auth.ConsoleApp
	switch {
	case c.Auth.Issuer == "":
		return nil // Keys alone.
	case app == "":
		return []string{"auth.console_app is not set: nobody can sign in to the console, and no user has a role in mast"}
	case strings.TrimSpace(app) != app:
		return []string{fmt.Sprintf("auth.console_app %q has space around it, so it is no app of ward's: nobody can sign in to the console, and no user has a role in mast", app)}
	}
	var out []string
	out = append(out, c.Auth.plainRoles()...)
	switch known, err := knownToWard(ctx, c.Auth.Issuer, app); {
	case err != nil:
		out = append(out, fmt.Sprintf("auth.console_app %q was not looked up: %v", app, err))
	case !known:
		out = append(out, fmt.Sprintf("auth.console_app %q does not exist at %s: nobody can sign in to the console, and no user has a role in mast", app, c.Auth.Issuer))
	}
	return out
}

// consoleServed warns that mast serves the console's app too, and is empty when
// it does not.
func (a Auth) consoleServed(apps []string) string {
	if a.ConsoleApp == "" || !slices.Contains(apps, a.ConsoleApp) {
		return ""
	}
	roles := slices.Clone(a.SettingsRoles)
	for _, l := range a.roleLists() {
		roles = append(roles, l.roles...)
	}
	return fmt.Sprintf("mast also serves the app that its operators sign in to, %q: whoever has one of the roles %s in that app has it in mast too, for every app; an app of its own for the console is safer", a.ConsoleApp, strings.Join(roles, ", "))
}

// plainRoles warns of the lists of roles that still take a name which other
// services use too, once another list takes mast's own names alone: whoever
// shares the console's app with other services has to change all three. Before
// they changed any, mast cannot tell that the app is shared, and says nothing.
func (a Auth) plainRoles() []string {
	plain := func(role string) bool {
		return slices.Contains([]string{"viewer", "editor", "publisher", "admin", "operator"}, role)
	}
	var out []string
	narrowed := false
	for _, l := range a.roleLists() {
		var left []string
		for _, r := range l.roles {
			if plain(r) {
				left = append(left, r)
			}
		}
		if len(left) > 0 {
			out = append(out, fmt.Sprintf("auth.%s still takes %s, which another service that shares auth.console_app may give for itself: list names of mast's own alone, such as mast.%s",
				l.field, strings.Join(left, ", "), strings.TrimSuffix(l.field, "_roles")))
		} else if len(l.roles) > 0 {
			narrowed = true
		}
	}
	if !narrowed {
		return nil
	}
	return out
}

// knownToWard asks the token endpoint of issuer, which names an unknown
// client before it looks at the rest of a request (RFC 6749, section 5.2).
// This one has no grant, so there is nothing to give for a known one either.
func knownToWard(ctx context.Context, issuer, app string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	form := url.Values{"client_id": {app}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(issuer, "/")+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// A redirect would turn the request into another, whose answer says
	// nothing about the app, and might leave for a host nobody named.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if to, err := resp.Location(); err == nil && resp.StatusCode/100 == 3 {
		return false, fmt.Errorf("%s redirects to %s; auth.issuer must be the address that answers itself", req.URL, to.Redacted())
	}
	var answer struct{ Error string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&answer); err != nil || answer.Error == "" {
		return false, fmt.Errorf("%s answered %s", req.URL, resp.Status)
	}
	switch answer.Error {
	case "invalid_client":
		return false, nil
	case "unsupported_grant_type", "invalid_request", "invalid_grant", "unauthorized_client":
		return true, nil
	}
	return false, fmt.Errorf("%s answered %s, %s", req.URL, resp.Status, answer.Error)
}
