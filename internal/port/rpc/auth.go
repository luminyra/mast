// Package rpc serves mast's FlagService, EventService, and ExperimentService
// over gRPC and HTTP/JSON via trans.
package rpc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/mast/internal/application/settings"
	evdomain "github.com/luminyra/mast/internal/domain/events"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"google.golang.org/grpc"
)

// ErrorDomain qualifies mast's API error reasons.
const ErrorDomain trans.Domain = "mast.luminyra.dev"

var (
	errUnauthenticated = ErrorDomain.Error(trans.Unauthenticated, "MAST_UNAUTHENTICATED", "Valid credentials are required.")
	errForbidden       = ErrorDomain.Error(trans.PermissionDenied, "MAST_FORBIDDEN", "You do not have permission for this app or action.")
	errReadOnly        = ErrorDomain.Error(trans.PermissionDenied, "MAST_READ_ONLY_KEY", "This key is read-only: it syncs and evaluates published flags and reports events and instances, and does nothing else.")
	errOtherEnv        = ErrorDomain.Error(trans.PermissionDenied, "MAST_KEY_ENVIRONMENT", "This read-only key belongs to another environment.")
	errAppDisabled     = ErrorDomain.Error(trans.PermissionDenied, "MAST_APP_DISABLED", "This app is turned off in mast.")
	errEventsOnly      = ErrorDomain.Error(trans.PermissionDenied, "MAST_EVENTS_ONLY", "mast only takes the platform's events of this app: its flags, experiments and schemas cannot be changed, and its users get and report nothing.")
	errNoSettings      = ErrorDomain.Error(trans.PermissionDenied, "MAST_NO_SETTINGS_ROLE", "Setting up apps takes one of the roles that auth.settings_roles lists.")
	errNoRole          = ErrorDomain.Error(trans.PermissionDenied, "MAST_NO_ROLE", "Your ward account has none of the roles that mast takes in its console app.")
	errOtherUser       = ErrorDomain.Error(trans.PermissionDenied, "MAST_OTHER_USER", "An access token is for its own user alone: leave out whom the request is about. Of the caller, only platform and client_version may be set.")
)

// ToPublic maps mast domain errors onto trans status codes and public messages.
var ToPublic = ErrorDomain.MapCodes(map[string]trans.Code{
	"MAST_NOT_FOUND":        trans.NotFound,
	"MAST_INVALID_ARGUMENT": trans.InvalidArgument,
	"MAST_CONFLICT":         trans.AlreadyExists,
	"MAST_RATE_LIMITED":     trans.ResourceExhausted,
	"MAST_UNAVAILABLE":      trans.Unavailable,

	"MAST_FAILED_PRECONDITION": trans.FailedPrecondition,
})

type principalKey struct{}

// Principal represents an authenticated caller: operator key, per-app key, or ward user.
type Principal struct {
	Kind     string // "operator", "app_key", "read_key", "user"
	ID       string
	Name     string // what to call a ward user: their username or email
	AppID    string
	Env      string // the only one of a read_key
	Role     string // of a user in mast: "viewer", "editor", "publisher" or none
	Operator bool
	// Settings says that a user may set up apps.
	Settings bool
	User     ward.Identity // of a user

	digest string // of an app's key
}

// userPrincipal is the principal of a ward user. Roles belong to the app that
// ward gave them in, whatever their names: only those of the console's app
// are roles in mast.
func (a *Auth) userPrincipal(id ward.Identity) Principal {
	p := Principal{
		Kind:  "user",
		ID:    id.UserID,
		Name:  cmp.Or(id.DisplayName(), id.UserID),
		AppID: id.AppID,
		User:  id,
	}
	if a.ConsoleApp != "" && id.AppID == a.ConsoleApp {
		p.Role, p.Settings = a.roleOf(id), id.HasRole(a.SettingsRoles...)
		if p.Settings && p.Role == "" {
			p.Role = Viewer // to see what they set up
		}
	}
	return p
}

// roleOf is the strongest role in mast that a user of the console's app has.
func (a *Auth) roleOf(id ward.Identity) string {
	switch {
	case id.HasRole(a.PublisherRoles...):
		return Publisher
	case id.HasRole(a.EditorRoles...):
		return Editor
	case id.HasRole(a.ViewerRoles...):
		return Viewer
	}
	return ""
}

// Caller is who a console session belongs to: their name, their strongest
// console role, and the apps it holds in.
type Caller struct {
	ID   string
	Name string
	Role string // "viewer", "editor" or "publisher"
	Via  string // "ward" or "key"
	Apps []string
	// Settings says that they may set up apps.
	Settings bool
}

// Apps are the apps that mast serves now, which operators change.
type Apps interface {
	// App returns what mast does for an app.
	App(id string) settings.State
	// IDs lists the apps, those turned off among them.
	IDs() []string
	// Key returns the key that has a digest, as settings.Digest makes it.
	Key(digest string) (settings.Key, bool)
}

// Verifier checks ward's access tokens and what a gateway signed, as
// *apps.Verifier.
type Verifier interface {
	Authenticate(ctx context.Context, authorization string) (context.Context, error)
	AuthenticateRequest(r *http.Request) (context.Context, error)
}

// Users checks who the users of the apps that mast serves are, of those turned
// off too, whom Check refuses, and those of consoleApp, the ward app of the web
// console, if any. config is all but the apps. logger is told whose app is gone.
func Users(served Apps, consoleApp string, config ward.VerifierConfig, logger *slog.Logger) *apps.Verifier {
	return &apps.Verifier{Config: config, Logger: logger, Apps: func() []string {
		ids := served.IDs()
		if consoleApp != "" && !slices.Contains(ids, consoleApp) {
			ids = append(slices.Clone(ids), consoleApp)
		}
		return ids
	}}
}

// ConsoleUsers checks who the users of consoleApp are by their access tokens
// alone. Every service behind the gateway has the secrets of config, and any of
// them could sign for an operator.
func ConsoleUsers(consoleApp string, config ward.VerifierConfig) (*ward.Verifier, error) {
	config.Apps, config.GatewaySecrets = []string{consoleApp}, nil
	return ward.NewVerifier(config)
}

// Auth authenticates operator keys (mo_), app backend keys (mk_), read-only
// keys of one environment (mr_), ward JWTs, and quay-signed Identity-*
// headers.
type Auth struct {
	Apps Apps
	// Verifier is nil without ward.
	Verifier Verifier
	// ConsoleApp is the ward app of the web console. The roles its users
	// hold in it count in every app mast serves, and no other app's do in any.
	ConsoleApp string
	// Console is the ConsoleUsers of ConsoleApp. Nobody has a role whom it does
	// not know, and without it nobody at all.
	Console Verifier
	// ViewerRoles, EditorRoles and PublisherRoles are the names in that app
	// of the roles Viewer, Editor and Publisher. SettingsRoles are those of
	// people who set up apps, who are viewers besides.
	ViewerRoles, EditorRoles, PublisherRoles, SettingsRoles []string

	operators map[string]string // by the digest of their key
}

// NewAuth returns an Auth that takes the keys of apps, those of operators, by
// name, and what verifier takes.
func NewAuth(apps Apps, operatorKeys map[string]string, verifier Verifier) *Auth {
	a := &Auth{Apps: apps, Verifier: verifier, operators: map[string]string{}}
	for name, k := range operatorKeys {
		if k != "" {
			a.operators[settings.Digest(k)] = name
		}
	}
	return a
}

// Authenticate fits trans mw.Authenticate.
func (a *Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	token, _ := strings.CutPrefix(authorization, "Bearer ")
	// Keys are found by their digest, which tells nothing of one by how long
	// that takes.
	switch {
	case token == authorization:
	case strings.HasPrefix(token, "mo_"):
		if name, ok := a.operators[settings.Digest(token)]; ok {
			return context.WithValue(ctx, principalKey{}, Principal{Kind: "operator", ID: "op:" + name, Operator: true}), nil
		}
		return ctx, errUnauthenticated
	case strings.HasPrefix(token, settings.Publish.Prefix()), strings.HasPrefix(token, settings.Read.Prefix()):
		digest := settings.Digest(token)
		k, ok := a.Apps.Key(digest)
		if !ok {
			return ctx, errUnauthenticated
		}
		// With its name, for the audit log and releases to tell the keys apart.
		p := Principal{Kind: "app_key", ID: "key:" + k.App + "/" + k.Name, AppID: k.App, digest: digest}
		if k.Kind != settings.Publish {
			p.Kind, p.ID, p.Env = "read_key", "read_key:"+k.App+"/"+k.Env+"/"+k.Name, k.Env
		}
		return context.WithValue(ctx, principalKey{}, p), nil
	}

	if a.Verifier == nil {
		return ctx, errUnauthenticated
	}

	ctx, err := a.Verifier.Authenticate(ctx, authorization)
	switch {
	case errors.Is(err, apps.ErrNoApps):
		return ctx, errUnauthenticated
	case errors.Is(err, apps.ErrNotServed): // It was deleted.
		return ctx, fmt.Errorf("%w: %w", errForbidden, err)
	case err != nil:
		return ctx, err
	}
	id, ok := ward.FromContext(ctx)
	// A user of such an ID would be taken for a visitor.
	if !ok || strings.HasPrefix(id.UserID, evdomain.AnonymousPrefix) {
		return ctx, errUnauthenticated
	}
	p := a.userPrincipal(id)
	if p.Role != "" {
		switch operator, err := a.operator(ctx, authorization); {
		case err == nil:
			p = a.userPrincipal(operator)
		case errors.Is(err, seal.ErrKeysUnavailable):
			return ctx, err
		default: // A gateway says who they are, which makes nobody an operator.
			p.Role, p.Settings = "", false
		}
	}
	return context.WithValue(ctx, principalKey{}, p), nil
}

// operator returns the user of the console's app whose access token
// authorization has.
func (a *Auth) operator(ctx context.Context, authorization string) (ward.Identity, error) {
	if a.Console == nil {
		return ward.Identity{}, errUnauthenticated
	}
	ctx, err := a.Console.Authenticate(ctx, authorization)
	if err != nil {
		return ward.Identity{}, err
	}
	id, ok := ward.FromContext(ctx)
	if !ok || strings.HasPrefix(id.UserID, evdomain.AnonymousPrefix) {
		return ward.Identity{}, errUnauthenticated
	}
	return id, nil
}

// Authorize fits trans mw.Authorize. It refuses, before the handler, an RPC
// that Methods does not list, a read-only key those not open to it, and a
// user those that neither their role nor being the app's user opens. Require
// checks the rest, which is in the request.
func (a *Auth) Authorize(ctx context.Context, _ ...string) error {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return errUnauthenticated
	}
	method, _ := grpc.Method(ctx)
	need := Methods[method]
	switch {
	case !need.declared():
		return errForbidden
	case p.Kind == "read_key" && !need.ReadKey:
		return errReadOnly
	case p.Kind == "app_key" && need.people():
		return errForbidden
	case p.Kind == "user" && !need.Own && !covers(p.Role, need.Role):
		return errForbidden
	case p.Kind == "user" && need.Settings && !p.Settings:
		return errNoSettings
	}
	return nil
}

// Admit is Require for an RPC about how mast is set up, which only people may
// call: it returns who does, for the audit log.
func (a *Auth) Admit(ctx context.Context) (appflags.Actor, error) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return appflags.Actor{}, errUnauthenticated
	}
	if method, _ := grpc.Method(ctx); !Methods[method].people() {
		return appflags.Actor{}, errForbidden
	}
	return appflags.Actor{Kind: "user", ID: p.ID}, a.Authorize(ctx)
}

// Still is Require for a call that has been let through and waits: the key may
// have been revoked since, or the app turned off.
func (a *Auth) Still(ctx context.Context, appID string, envs ...string) (Grant, error) {
	if p, _ := ctx.Value(principalKey{}).(Principal); p.digest != "" {
		if _, ok := a.Apps.Key(p.digest); !ok {
			return Grant{}, errUnauthenticated
		}
	}
	return a.Require(ctx, appID, envs...)
}

// Grant is a call that Require let through.
type Grant struct {
	// Actor is the caller, for the audit log.
	Actor appflags.Actor
	// Own is set for a user of the app who has no role for the call. The
	// request must then be about them, and see no more than is theirs.
	Own *ward.Identity
	// ReadKey is set for a read-only key.
	ReadKey bool
	// AppOff is set for a key of an app that is turned off, which gets no more
	// than such an app may have.
	AppOff bool
}

// Only the app's publishing key may report events and bind visitors in a
// managed namespace. A Ward session, even that of an editor, is not such a key.
func (g Grant) canReportManaged() bool {
	return g.Actor.Kind == "service" && !g.ReadKey
}

// Require checks that the caller may make the RPC of ctx, as Methods says,
// about appID and envs.
func (a *Auth) Require(ctx context.Context, appID string, envs ...string) (Grant, error) {
	method, _ := grpc.Method(ctx)
	return a.Check(ctx, Methods[method], appID, envs...)
}

// Check is Require for a call that is no RPC, open to those in need. A
// read-only key is held to envs, all of which must be its own.
func (a *Auth) Check(ctx context.Context, need Access, appID string, envs ...string) (Grant, error) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return Grant{}, errUnauthenticated
	}
	app := a.Apps.App(appID)
	mayRead := app.Served || need.Deleted && (p.Operator || p.Settings)
	if !need.declared() || !mayRead {
		return Grant{}, errForbidden
	}
	// Whoever operates mast goes on with an app that is turned off.
	off := app.Served && !app.Enabled && p.AppID == appID && p.Role == ""
	if off && (!need.WhenOff || p.Kind == "user") {
		return Grant{}, errAppDisabled
	}
	if app.EventsOnly && (need.Role != Viewer || p.AppID == appID && p.Role == "") {
		return Grant{}, errEventsOnly
	}
	switch {
	case p.Operator:
		return Grant{Actor: appflags.Actor{Kind: "user", ID: p.ID}}, nil
	case p.Kind == "user":
		g := Grant{Actor: appflags.Actor{Kind: "user", ID: p.ID}}
		if covers(p.Role, need.Role) {
			return g, nil
		}
		if need.Own && p.ID != "" && p.AppID == appID {
			g.Own = &p.User
			return g, nil
		}
	case p.AppID != appID:
	case p.Kind == "app_key" && !need.people():
		return Grant{Actor: appflags.Actor{Kind: "service", ID: p.ID}, AppOff: off}, nil
	case p.Kind == "read_key":
		if !need.ReadKey {
			return Grant{}, errReadOnly
		}
		for _, env := range envs {
			if env != p.Env {
				return Grant{}, errOtherEnv
			}
		}
		return Grant{Actor: appflags.Actor{Kind: "service", ID: p.ID}, ReadKey: true, AppOff: off}, nil
	}
	return Grant{}, errForbidden
}

// Caller returns who sent the request of ctx, who must have role at least, and
// what they may do. A read-only key is refused, and so is everybody when role
// is none in mast: whoever wrote the endpoint did not say who may call it.
func (a *Auth) Caller(ctx context.Context, role string) (Caller, error) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return Caller{}, errUnauthenticated
	}
	if !(Access{Role: role}).declared() {
		return Caller{}, errForbidden
	}
	switch p.Kind {
	case "operator":
		return Caller{ID: p.ID, Name: p.ID, Role: "publisher", Via: "key", Settings: true, Apps: slices.Clone(a.Apps.IDs())}, nil
	case "app_key":
		return Caller{ID: p.ID, Name: p.ID, Role: "publisher", Via: "key", Apps: []string{p.AppID}}, nil
	case "read_key":
		return Caller{}, errReadOnly
	}
	if p.Role == "" {
		return Caller{}, errNoRole
	}
	if !covers(p.Role, role) {
		return Caller{}, errForbidden
	}
	return Caller{ID: p.ID, Name: p.Name, Role: p.Role, Via: "ward", Settings: p.Settings, Apps: slices.Clone(a.Apps.IDs())}, nil
}

// Middleware returns the standard trans gRPC/HTTP middleware stack for mast.
func Middleware(auth *Auth, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		// mw.Authorize hides the error of its check behind a general one.
		mw.MapErrors(func(err error) error {
			for _, known := range []error{errReadOnly, errForbidden, errNoSettings} {
				if errors.Is(err, known) {
					return known
				}
			}
			return err
		}),
		mw.Authorize(auth.Authorize),
		mw.MapErrors(ToPublic),
	}
}
