// Package rpc serves mast's FlagService, EventService, and ExperimentService
// over gRPC and HTTP/JSON via trans.
package rpc

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"slices"
	"strings"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc"
)

// ErrorDomain qualifies mast's API error reasons.
const ErrorDomain trans.Domain = "mast.luminyra.dev"

var (
	errUnauthenticated = ErrorDomain.Error(trans.Unauthenticated, "MAST_UNAUTHENTICATED", "Valid credentials are required.")
	errForbidden       = ErrorDomain.Error(trans.PermissionDenied, "MAST_FORBIDDEN", "You do not have permission for this app or action.")
	errReadOnly        = ErrorDomain.Error(trans.PermissionDenied, "MAST_READ_ONLY_KEY", "This key is read-only: it syncs and evaluates published flags and reports events and instances, and does nothing else.")
	errOtherEnv        = ErrorDomain.Error(trans.PermissionDenied, "MAST_KEY_ENVIRONMENT", "This read-only key belongs to another environment.")
	errNoRole          = ErrorDomain.Error(trans.PermissionDenied, "MAST_NO_ROLE", "Your ward account has none of the roles viewer, editor and publisher in this app.")
)

// ToPublic maps mast domain errors onto trans status codes and public messages.
var ToPublic = ErrorDomain.MapCodes(map[string]trans.Code{
	"MAST_NOT_FOUND":        trans.NotFound,
	"MAST_INVALID_ARGUMENT": trans.InvalidArgument,
	"MAST_CONFLICT":         trans.AlreadyExists,
	"MAST_RATE_LIMITED":     trans.ResourceExhausted,
	"MAST_UNAVAILABLE":      trans.Unavailable,
})

// readKeyMethods are the RPCs open to a read-only key. Each checks the app and
// the environment with RequireSync.
var readKeyMethods = []string{
	mastv1.FlagService_PollRelease_FullMethodName,
	mastv1.FlagService_Snapshot_FullMethodName,
	mastv1.FlagService_Evaluate_FullMethodName,
	mastv1.FlagService_ReportInstance_FullMethodName,
	mastv1.EventService_IngestEvents_FullMethodName,
	mastv1.EventService_AliasIdentity_FullMethodName,
}

type principalKey struct{}

// Principal represents an authenticated caller: operator key, per-app key, or ward user.
type Principal struct {
	Kind     string // "operator", "app_key", "read_key", "user"
	ID       string
	Name     string // what to call a ward user: their username or email
	AppID    string
	Env      string // the only one of a read_key
	Roles    []string
	Operator bool
}

func userPrincipal(id ward.Identity) Principal {
	return Principal{
		Kind:  "user",
		ID:    id.UserID,
		Name:  cmp.Or(id.Username, id.Email, id.UserID),
		AppID: id.AppID,
		Roles: id.Roles,
	}
}

// Caller is who a console session belongs to: their name, their strongest
// console role, and the apps it holds in.
type Caller struct {
	ID   string
	Name string
	Role string // "viewer", "editor" or "publisher"
	Via  string // "ward" or "key"
	Apps []string
}

// Auth authenticates operator keys (mo_), app backend keys (mk_), read-only
// keys of one environment (mr_), ward JWTs, and quay-signed Identity-*
// headers.
type Auth struct {
	Apps     []string
	Verifier *ward.Verifier
	// ConsoleApp is the ward app of the web console. The console roles its
	// users hold in it count in every app mast serves.
	ConsoleApp string

	appHashes  map[[sha256.Size]byte]string
	readHashes map[[sha256.Size]byte]Principal
	opHashes   map[[sha256.Size]byte]string
}

// NewAuth constructs an Auth instance with constant-time key verification.
// readKeys are by app and environment.
func NewAuth(apps []string, appKeys map[string][]string, readKeys map[string]map[string][]string, operatorKeys map[string]string, verifier *ward.Verifier) *Auth {
	a := &Auth{
		Apps:       apps,
		Verifier:   verifier,
		appHashes:  map[[sha256.Size]byte]string{},
		readHashes: map[[sha256.Size]byte]Principal{},
		opHashes:   map[[sha256.Size]byte]string{},
	}
	for app, list := range appKeys {
		for _, k := range list {
			if k != "" {
				a.appHashes[sha256.Sum256([]byte(k))] = app
			}
		}
	}
	for app, envs := range readKeys {
		for env, list := range envs {
			for _, k := range list {
				if k != "" {
					a.readHashes[sha256.Sum256([]byte(k))] = Principal{Kind: "read_key", ID: "read_key:" + app + "/" + env, AppID: app, Env: env}
				}
			}
		}
	}
	for name, k := range operatorKeys {
		if k != "" {
			a.opHashes[sha256.Sum256([]byte(k))] = name
		}
	}
	return a
}

// Authenticate fits trans mw.Authenticate.
func (a *Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	token, hasBearer := strings.CutPrefix(authorization, "Bearer ")
	if hasBearer && strings.HasPrefix(token, "mo_") {
		if name, ok := matchHash(a.opHashes, token); ok {
			return context.WithValue(ctx, principalKey{}, Principal{
				Kind:     "operator",
				ID:       "op:" + name,
				Operator: true,
			}), nil
		}
		return ctx, errUnauthenticated
	}
	if hasBearer && strings.HasPrefix(token, "mk_") {
		if app, ok := matchHash(a.appHashes, token); ok {
			return context.WithValue(ctx, principalKey{}, Principal{
				Kind:  "app_key",
				ID:    "key:" + app,
				AppID: app,
			}), nil
		}
		return ctx, errUnauthenticated
	}
	if hasBearer && strings.HasPrefix(token, "mr_") {
		if p, ok := matchHash(a.readHashes, token); ok {
			return context.WithValue(ctx, principalKey{}, p), nil
		}
		return ctx, errUnauthenticated
	}

	if a.Verifier == nil {
		return ctx, errUnauthenticated
	}

	ctx, err := a.Verifier.Authenticate(ctx, authorization)
	if err != nil {
		return ctx, err
	}
	if id, ok := ward.FromContext(ctx); ok {
		return context.WithValue(ctx, principalKey{}, userPrincipal(id)), nil
	}
	return ctx, errUnauthenticated
}

// Authorize fits trans mw.Authorize. It refuses a read-only key every RPC but
// readKeyMethods, new ones included; app and role checks happen per RPC.
func (a *Auth) Authorize(ctx context.Context, _ ...string) error {
	if p, _ := ctx.Value(principalKey{}).(Principal); p.Kind == "read_key" {
		if method, _ := grpc.Method(ctx); !slices.Contains(readKeyMethods, method) {
			return errReadOnly
		}
	}
	return nil
}

// RequireApp verifies the caller is allowed to operate on appID and returns the audit Actor.
// writeRole optionally names a console role ("editor", "publisher") required for ward users.
// It refuses read-only keys, whatever the role: RequireSync is for what they may do.
func (a *Auth) RequireApp(ctx context.Context, appID string, writeRole string) (appflags.Actor, error) {
	if len(a.Apps) > 0 && !slices.Contains(a.Apps, appID) {
		return appflags.Actor{}, errForbidden
	}
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return appflags.Actor{}, errUnauthenticated
	}
	if p.Operator {
		return appflags.Actor{Kind: "user", ID: p.ID}, nil
	}
	if p.Kind == "app_key" {
		if p.AppID != appID {
			return appflags.Actor{}, errForbidden
		}
		return appflags.Actor{Kind: "service", ID: p.ID}, nil
	}
	if p.Kind == "read_key" {
		if p.AppID != appID {
			return appflags.Actor{}, errForbidden
		}
		return appflags.Actor{}, errReadOnly
	}
	// Ward user.
	console := a.ConsoleApp != "" && p.AppID == a.ConsoleApp
	if p.AppID != "" && p.AppID != appID && !console && !slices.Contains(p.Roles, "operator") {
		return appflags.Actor{}, errForbidden
	}
	if writeRole == "" && console && p.AppID != appID {
		// The console signs its users in for its own app, so signing in
		// alone says nothing about another app.
		writeRole = "viewer"
	}
	if writeRole != "" && !hasConsoleRole(p.Roles, writeRole) {
		return appflags.Actor{}, errForbidden
	}
	return appflags.Actor{Kind: "user", ID: p.ID}, nil
}

// RequireSync is RequireApp for the calls with which a backend syncs and
// evaluates flags and reports. A read-only key may make them too, in its own
// app and in envs, all of which must be its environment.
func (a *Auth) RequireSync(ctx context.Context, appID, role string, envs ...string) error {
	p, _ := ctx.Value(principalKey{}).(Principal)
	if p.Kind != "read_key" || p.AppID != appID {
		_, err := a.RequireApp(ctx, appID, role)
		return err
	}
	for _, env := range envs {
		if env != p.Env {
			return errOtherEnv
		}
	}
	return nil
}

// Caller returns who sent the request of ctx and what they may do. A ward
// user without a console role is refused, and so is a read-only key.
func (a *Auth) Caller(ctx context.Context) (Caller, error) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	if !ok {
		return Caller{}, errUnauthenticated
	}
	switch p.Kind {
	case "operator":
		return Caller{ID: p.ID, Name: p.ID, Role: "publisher", Via: "key", Apps: slices.Clone(a.Apps)}, nil
	case "app_key":
		return Caller{ID: p.ID, Name: p.ID, Role: "publisher", Via: "key", Apps: []string{p.AppID}}, nil
	case "read_key":
		return Caller{}, errReadOnly
	}
	c := Caller{ID: p.ID, Name: p.Name, Via: "ward", Apps: []string{p.AppID}}
	if p.AppID == a.ConsoleApp || slices.Contains(p.Roles, "operator") {
		c.Apps = slices.Clone(a.Apps)
	}
	for _, role := range []string{"publisher", "editor", "viewer"} {
		if hasConsoleRole(p.Roles, role) {
			c.Role = role
			return c, nil
		}
	}
	return Caller{}, errNoRole
}

func hasConsoleRole(roles []string, needed string) bool {
	if len(roles) == 0 {
		return false
	}
	for _, r := range roles {
		if r == "operator" || r == "admin" || r == "publisher" {
			return true
		}
		if needed == "editor" && r == "editor" {
			return true
		}
		if needed == "viewer" && (r == "viewer" || r == "editor") {
			return true
		}
	}
	return false
}

func matchHash[V any](table map[[sha256.Size]byte]V, secret string) (V, bool) {
	sum := sha256.Sum256([]byte(secret))
	for h, val := range table {
		if subtle.ConstantTimeCompare(h[:], sum[:]) == 1 {
			return val, true
		}
	}
	var none V
	return none, false
}

// Middleware returns the standard trans gRPC/HTTP middleware stack for mast.
func Middleware(auth *Auth, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		// mw.Authorize hides the error of its check behind a general one.
		mw.MapErrors(func(err error) error {
			if errors.Is(err, errReadOnly) {
				return errReadOnly
			}
			return err
		}),
		mw.Authorize(auth.Authorize),
		mw.MapErrors(ToPublic),
	}
}
