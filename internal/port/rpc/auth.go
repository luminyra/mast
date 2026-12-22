// Package rpc serves mast's FlagService, EventService, and ExperimentService
// over gRPC and HTTP/JSON via trans.
package rpc

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/errs"
	appflags "github.com/luminyra/mast/internal/application/flags"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc/metadata"
)

// ErrorDomain qualifies mast's API error reasons.
const ErrorDomain trans.Domain = "mast.luminyra.dev"

var (
	errUnauthenticated = ErrorDomain.Error(trans.Unauthenticated, "MAST_UNAUTHENTICATED", "Valid credentials are required.")
	errForbidden       = ErrorDomain.Error(trans.PermissionDenied, "MAST_FORBIDDEN", "You do not have permission for this app or action.")
	errNoRole          = ErrorDomain.Error(trans.PermissionDenied, "MAST_NO_ROLE", "Your ward account has none of the roles viewer, editor and publisher in this app.")
)

var statusMap = map[string]trans.Code{
	"MAST_NOT_FOUND":        trans.NotFound,
	"MAST_INVALID_ARGUMENT": trans.InvalidArgument,
	"MAST_CONFLICT":         trans.AlreadyExists,
	"MAST_FORBIDDEN":        trans.PermissionDenied,
	"MAST_RATE_LIMITED":     trans.ResourceExhausted,
}

// ToPublic maps mast domain errors onto trans status codes and public messages.
func ToPublic(err error) error {
	code, _ := errs.Code.Outer(err)
	status, ok := statusMap[code]
	if !ok {
		return err
	}
	msg, _ := errs.Public.Outer(err)
	return errs.Wrap(ErrorDomain.Error(status, code, msg), err.Error())
}

// IdentityHeaders forwarded from HTTP gateway to gRPC metadata.
var IdentityHeaders = []string{
	pass.HeaderIssuer, pass.HeaderSubject, pass.HeaderApp, pass.HeaderSession, pass.HeaderDevice,
	pass.HeaderPlatform, pass.HeaderRoles, pass.HeaderOrg, pass.HeaderOrgRoles, pass.HeaderScopes,
	pass.HeaderAuthMethod, pass.HeaderClientIP, pass.HeaderSignature,
}

type principalKey struct{}

// Principal represents an authenticated caller: operator key, per-app key, or ward user.
type Principal struct {
	Kind     string // "operator", "app_key", "user"
	ID       string
	Name     string // what to call a ward user: their username or email
	AppID    string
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

// Auth authenticates operator keys (mo_), app backend keys (mk_), ward JWTs,
// and quay-signed Identity-* headers.
type Auth struct {
	Apps     []string
	Verifier *ward.Verifier
	Gateway  bool
	// ConsoleApp is the ward app of the web console. The console roles its
	// users hold in it count in every app mast serves.
	ConsoleApp string

	appHashes map[[sha256.Size]byte]string
	opHashes  map[[sha256.Size]byte]string
}

// NewAuth constructs an Auth instance with constant-time key verification.
func NewAuth(apps []string, appKeys map[string][]string, operatorKeys map[string]string, verifier *ward.Verifier, gateway bool) *Auth {
	a := &Auth{
		Apps:      apps,
		Verifier:  verifier,
		Gateway:   gateway,
		appHashes: map[[sha256.Size]byte]string{},
		opHashes:  map[[sha256.Size]byte]string{},
	}
	for app, list := range appKeys {
		for _, k := range list {
			if k != "" {
				a.appHashes[sha256.Sum256([]byte(k))] = app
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

	if a.Verifier == nil {
		return ctx, errUnauthenticated
	}

	md, _ := metadata.FromIncomingContext(ctx)
	if a.Gateway && len(md.Get(pass.HeaderSignature)) > 0 {
		id, err := a.Verifier.ReadIdentity(metadataCarrier(md))
		if err != nil {
			return ctx, err
		}
		p := id.Pass()
		ctx = pass.WithIdentity(seal.WithClaims(ctx, p.Claims()), p)
		return context.WithValue(ctx, principalKey{}, userPrincipal(id)), nil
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

// Authorize fits trans mw.Authorize; fine-grained app & role checks happen per RPC.
func (a *Auth) Authorize(_ context.Context, _ ...string) error { return nil }

// RequireApp verifies the caller is allowed to operate on appID and returns the audit Actor.
// writeRole optionally names a console role ("editor", "publisher") required for ward users.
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

// Caller returns who sent the request of ctx and what they may do. A ward
// user without a console role is refused.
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

func matchHash(table map[[sha256.Size]byte]string, secret string) (string, bool) {
	sum := sha256.Sum256([]byte(secret))
	for h, val := range table {
		if subtle.ConstantTimeCompare(h[:], sum[:]) == 1 {
			return val, true
		}
	}
	return "", false
}

type metadataCarrier metadata.MD

func (m metadataCarrier) Get(name string) string { return strings.Join(metadata.MD(m).Get(name), "\n") }
func (m metadataCarrier) Set(name, value string) { metadata.MD(m).Set(name, value) }
func (m metadataCarrier) Del(name string)        { metadata.MD(m).Delete(name) }
func (m metadataCarrier) Keys() []string         { return slices.Collect(maps.Keys(m)) }

// Middleware returns the standard trans gRPC/HTTP middleware stack for mast.
func Middleware(auth *Auth, logger *slog.Logger) []mw.Server {
	return []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(auth.Authorize),
		mw.MapErrors(ToPublic),
	}
}
