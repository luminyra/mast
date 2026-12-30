package rpc

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/mast/internal/testkit/static"
	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc/metadata"
)

func as(p Principal) context.Context {
	return context.WithValue(context.Background(), principalKey{}, p)
}

// withRoles gives a the names that mast takes unless it is configured
// otherwise.
func withRoles(a *Auth) *Auth {
	a.ViewerRoles = []string{"mast.viewer", "viewer"}
	a.EditorRoles = []string{"mast.editor", "editor"}
	a.PublisherRoles = []string{"mast.publisher", "publisher", "admin", "operator"}
	return a
}

// Roles count as mast's when they are of the console's app, and then in every
// app; the same names in another app mean nothing, in that app either.
func TestOnlyConsoleRolesCount(t *testing.T) {
	type identity = ward.Identity
	for name, tc := range map[string]struct {
		console string
		who     identity
		role    string // none is refused
	}{
		"viewer":                      {"console", identity{AppID: "console", Roles: []string{"viewer"}}, "viewer"},
		"the strongest":               {"console", identity{AppID: "console", Roles: []string{"viewer", "publisher", "editor"}}, "publisher"},
		"admin":                       {"console", identity{AppID: "console", Roles: []string{"admin"}}, "publisher"},
		"operator":                    {"console", identity{AppID: "console", Roles: []string{"operator"}}, "publisher"},
		"viewer, new name":            {"console", identity{AppID: "console", Roles: []string{"mast.viewer"}}, "viewer"},
		"editor, new name":            {"console", identity{AppID: "console", Roles: []string{"mast.editor"}}, "editor"},
		"publisher, new name":         {"console", identity{AppID: "console", Roles: []string{"mast.publisher"}}, "publisher"},
		"both names":                  {"console", identity{AppID: "console", Roles: []string{"mast.editor", "editor"}}, "editor"},
		"the strongest of both":       {"console", identity{AppID: "console", Roles: []string{"mast.viewer", "editor"}}, "editor"},
		"another service's role":      {"console", identity{AppID: "console", Roles: []string{"quay.publisher", "till.admin"}}, ""},
		"no role":                     {"console", identity{AppID: "console"}, ""},
		"an app's mast.publisher":     {"console", identity{AppID: "shop", Roles: []string{"mast.publisher"}}, ""},
		"another role":                {"console", identity{AppID: "console", Roles: []string{"ward.admin", "Viewer", ""}}, ""},
		"a role in an organization":   {"console", identity{AppID: "console", OrganizationRoles: []string{"publisher"}}, ""},
		"an app's publisher":          {"console", identity{AppID: "shop", Roles: []string{"publisher", "operator"}}, ""},
		"without a console":           {"", identity{AppID: "shop", Roles: []string{"publisher", "operator"}}, ""},
		"without a console or an app": {"", identity{Roles: []string{"publisher", "operator"}}, ""},
		"the console, served too":     {"shop", identity{AppID: "shop", Roles: []string{"editor"}}, "editor"},
	} {
		a := withRoles(NewAuth(static.New("shop", "blog"), nil, nil))
		a.ConsoleApp = tc.console
		tc.who.UserID = "u-1"
		ctx := as(a.userPrincipal(tc.who))
		c, err := a.Caller(ctx, Viewer)
		if (err == nil) != (tc.role != "") || c.Role != tc.role || err == nil && !slices.Equal(c.Apps, a.Apps.IDs()) {
			t.Errorf("%s: Caller = %+v, %v, want role %q", name, c, err, tc.role)
		}
		for _, need := range roles {
			for _, app := range a.Apps.IDs() {
				if _, err := a.Check(ctx, Access{Role: need}, app); (err == nil) != covers(tc.role, need) {
					t.Errorf("%s: %s of %s = %v", name, need, app, err)
				}
			}
		}
		if _, err := a.Check(ctx, Access{Role: Viewer}, "other"); err == nil {
			t.Errorf("%s: reaches an app that mast does not serve", name)
		}
	}
}

// In an app that other services share, mast can be told to take its own names
// alone.
func TestPlainRolesCanBeLeftOut(t *testing.T) {
	a := NewAuth(static.New("shop"), nil, nil)
	a.ConsoleApp = "console"
	a.ViewerRoles, a.EditorRoles, a.PublisherRoles = []string{"mast.viewer"}, []string{"mast.editor"}, []string{"mast.publisher"}
	for want, held := range map[string][]string{
		"":        {"viewer", "editor", "publisher", "admin", "operator"},
		Viewer:    {"publisher", "mast.viewer"},
		Editor:    {"mast.editor", "mast.viewer"},
		Publisher: {"mast.publisher"},
	} {
		c, err := a.Caller(as(a.userPrincipal(ward.Identity{UserID: "u-1", AppID: "console", Roles: held})), Viewer)
		if c.Role != want || want == "" && !errors.Is(err, errNoRole) {
			t.Errorf("%q: Caller = %+v, %v, want role %q", held, c, err, want)
		}
	}
}

func TestUserPrincipalNameFallback(t *testing.T) {
	a := Auth{}
	id := ward.Identity{UserID: "u-1", Email: "ada@example.test"}
	if got := a.userPrincipal(id).Name; got != id.Email {
		t.Fatalf("without username: got %q", got)
	}
	id.Email = ""
	if got := a.userPrincipal(id).Name; got != id.UserID {
		t.Fatalf("without username or email: got %q", got)
	}
}

func TestCaller(t *testing.T) {
	a := withRoles(NewAuth(static.New("shop", "blog"), nil, nil))
	a.ConsoleApp = "console"
	ada := as(a.userPrincipal(ward.Identity{UserID: "u-1", Username: "ada", Email: "ada@example.test", AppID: "console", Roles: []string{"editor"}}))
	if c, err := a.Caller(ada, Editor); err != nil || c.ID != "u-1" || c.Name != "ada" || c.Via != "ward" {
		t.Errorf("console editor = %+v, %v", c, err)
	}
	if _, err := a.Caller(ada, Publisher); err == nil {
		t.Error("an editor is a publisher")
	}
	if _, err := a.Caller(context.Background(), Viewer); err == nil {
		t.Error("nobody is a caller")
	}
}

// A call that nobody declared who may make is refused to all, and so is a
// user of the app without its being theirs.
func TestUndeclaredCallsAreRefused(t *testing.T) {
	a := NewAuth(static.New("shop"), nil, nil)
	for name, p := range map[string]Principal{
		"an operator": {Kind: "operator", Operator: true},
		"a key":       {Kind: "app_key", AppID: "shop"},
		"a user":      {Kind: "user", ID: "u-1", AppID: "shop", Role: Publisher},
	} {
		if err := a.Authorize(as(p)); err == nil {
			t.Errorf("Authorize lets %s through", name)
		}
		if _, err := a.Require(as(p), "shop"); err == nil {
			t.Errorf("Require lets %s through", name)
		}
		for _, role := range []string{"", "Viewer", "admin"} {
			if _, err := a.Caller(as(p), role); err == nil {
				t.Errorf("Caller lets %s through for role %q", name, role)
			}
			if _, err := a.Check(as(p), Access{Role: role, Own: true, ReadKey: true}, "shop"); err == nil {
				t.Errorf("Check lets %s through for role %q", name, role)
			}
		}
	}
	user := as(a.userPrincipal(ward.Identity{UserID: "u-1", AppID: "shop"}))
	if g, err := a.Check(user, Access{Role: Viewer, Own: true}, "shop"); err != nil || g.Own == nil || g.Own.UserID != "u-1" {
		t.Errorf("a user's own = %+v, %v", g, err)
	}
	if _, err := a.Check(user, Access{Role: Viewer}, "shop"); err == nil {
		t.Error("a user reads what is not theirs")
	}
}

// A gateway's signature names the caller; headers without it name nobody.
func TestGatewayIdentity(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	config := ward.VerifierConfig{
		Issuer: "https://auth.example.com", Apps: []string{"shop"}, GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)},
	}
	verifier, err := ward.NewVerifier(config)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	headers := pass.MapCarrier{}
	if err := signer.Write(headers, pass.Identity{Issuer: "https://auth.example.com", Subject: "u-1", App: "shop", Roles: []string{"editor"}}); err != nil {
		t.Fatal(err)
	}
	a := withRoles(NewAuth(static.New("shop").Publish("shop", "mk_1"), nil, verifier))
	a.ConsoleApp = "shop"
	if a.Console, err = ConsoleUsers("shop", config); err != nil {
		t.Fatal(err)
	}
	call := func(authorization string, change func(metadata.MD)) (Caller, error) {
		md := metadata.New(headers)
		change(md)
		ctx, err := a.Authenticate(metadata.NewIncomingContext(t.Context(), md), authorization)
		if err != nil {
			return Caller{}, err
		}
		return a.Caller(ctx, Viewer)
	}
	// Who has the gateway's secret can sign any role, so none counts in mast.
	if c, err := call("", func(metadata.MD) {}); !errors.Is(err, errNoRole) {
		t.Errorf("a signed identity with a role = %+v, %v", c, err)
	}
	ctx, err := a.Authenticate(metadata.NewIncomingContext(t.Context(), metadata.New(headers)), "")
	if err != nil {
		t.Fatal(err)
	}
	if g, err := a.Check(ctx, Access{Role: Viewer, Own: true}, "shop"); err != nil || g.Own == nil || g.Own.UserID != "u-1" {
		t.Errorf("what is the signed user's own = %+v, %v", g, err)
	}
	if c, err := call("Bearer mk_1", func(metadata.MD) {}); err != nil || c.ID != "key:shop/ci" {
		t.Errorf("a key beside an identity = %+v, %v; want the key", c, err)
	}
	if c, err := call("", func(md metadata.MD) { md.Set(pass.HeaderRoles, "publisher") }); err == nil {
		t.Errorf("a changed identity = %+v", c)
	}
	if c, err := call("", func(md metadata.MD) { md.Delete(pass.HeaderSignature) }); err == nil {
		t.Errorf("an unsigned identity = %+v", c)
	}
}
