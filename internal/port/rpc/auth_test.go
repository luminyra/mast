package rpc

import (
	"context"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/luminyra/seal/pass"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc/metadata"
)

func as(p Principal) context.Context {
	return context.WithValue(context.Background(), principalKey{}, p)
}

func TestConsoleRolesReachEveryApp(t *testing.T) {
	a := NewAuth([]string{"shop", "blog"}, nil, nil, nil, nil)
	a.ConsoleApp = "console"
	user := func(app string, roles ...string) context.Context {
		return as(userPrincipal(ward.Identity{UserID: "u-1", AppID: app, Roles: roles}))
	}
	for name, tc := range map[string]struct {
		ctx  context.Context
		app  string
		need string
		ok   bool
	}{
		"console viewer reads":              {user("console", "viewer"), "shop", "viewer", true},
		"console viewer does not edit":      {user("console", "viewer"), "shop", "editor", false},
		"console editor does not publish":   {user("console", "editor"), "blog", "publisher", false},
		"console publisher publishes":       {user("console", "publisher"), "blog", "publisher", true},
		"console user without a role":       {user("console"), "shop", "", false},
		"unknown app":                       {user("console", "publisher"), "other", "viewer", false},
		"another app's publisher":           {user("shop", "publisher"), "blog", "viewer", false},
		"an app's own publisher":            {user("shop", "publisher"), "shop", "publisher", true},
		"an app's user without a role":      {user("shop"), "shop", "", true},
		"an app's user does not read flags": {user("shop"), "shop", "viewer", false},
	} {
		if _, err := a.RequireApp(tc.ctx, tc.app, tc.need); (err == nil) != tc.ok {
			t.Errorf("%s: RequireApp = %v, want ok %v", name, err, tc.ok)
		}
	}
}

func TestCaller(t *testing.T) {
	a := NewAuth([]string{"shop", "blog"}, nil, nil, nil, nil)
	a.ConsoleApp = "console"
	c, err := a.Caller(as(userPrincipal(ward.Identity{UserID: "u-1", Username: "ada", Email: "ada@example.test", AppID: "console", Roles: []string{"viewer", "editor"}})))
	if err != nil || c.Name != "ada" || c.Role != "editor" || c.Via != "ward" || !slices.Equal(c.Apps, []string{"shop", "blog"}) {
		t.Errorf("console editor = %+v, %v", c, err)
	}
	c, err = a.Caller(as(userPrincipal(ward.Identity{UserID: "u-2", Email: "bob@example.test", AppID: "shop", Roles: []string{"viewer"}})))
	if err != nil || c.Name != "bob@example.test" || !slices.Equal(c.Apps, []string{"shop"}) {
		t.Errorf("app viewer = %+v, %v", c, err)
	}
	if _, err := a.Caller(as(userPrincipal(ward.Identity{UserID: "u-3", AppID: "console"}))); err == nil {
		t.Error("a user without a role is a caller")
	}
	if _, err := a.Caller(context.Background()); err == nil {
		t.Error("nobody is a caller")
	}
}

// A gateway's signature names the caller; headers without it name nobody.
func TestGatewayIdentity(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	verifier, err := ward.NewVerifier(ward.VerifierConfig{
		Issuer: "https://auth.example.com", Apps: []string{"shop"}, GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)},
	})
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
	a := NewAuth([]string{"shop"}, map[string][]string{"shop": {"mk_1"}}, nil, nil, verifier)
	call := func(authorization string, change func(metadata.MD)) (Caller, error) {
		md := metadata.New(headers)
		change(md)
		ctx, err := a.Authenticate(metadata.NewIncomingContext(t.Context(), md), authorization)
		if err != nil {
			return Caller{}, err
		}
		return a.Caller(ctx)
	}
	if c, err := call("", func(metadata.MD) {}); err != nil || c.ID != "u-1" || c.Role != "editor" || c.Via != "ward" {
		t.Errorf("signed identity = %+v, %v", c, err)
	}
	if c, err := call("Bearer mk_1", func(metadata.MD) {}); err != nil || c.ID != "key:shop" {
		t.Errorf("a key beside an identity = %+v, %v; want the key", c, err)
	}
	if c, err := call("", func(md metadata.MD) { md.Set(pass.HeaderRoles, "publisher") }); err == nil {
		t.Errorf("a changed identity = %+v", c)
	}
	if c, err := call("", func(md metadata.MD) { md.Delete(pass.HeaderSignature) }); err == nil {
		t.Errorf("an unsigned identity = %+v", c)
	}
}
