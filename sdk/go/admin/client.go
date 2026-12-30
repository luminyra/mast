// Package admin calls mast's operator API from a trusted Go backend.
// For app-scoped operations use github.com/luminyra/mast/sdk/go.
package admin

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"strings"

	adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// ClientConfig identifies the server. Credentials belong to each request.
type ClientConfig struct {
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"mast's gRPC address, host:port or disc:///mast"`
	// Insecure sends tokens in cleartext. Only use it on a private network.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE"`
}

// Client shares a connection across operators. Use [AsOperator] for each call.
type Client struct {
	conn        *grpc.ClientConn
	Admin       adminv1.AdminServiceClient
	Flags       mastv1.FlagServiceClient
	Events      mastv1.EventServiceClient
	Experiments mastv1.ExperimentServiceClient
}

// Dial connects on first use with TLS by default and preserves server statuses.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect accepts discovery, TLS and middleware options from trans/rpc.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if strings.TrimSpace(cfg.Address) == "" {
		return nil, errors.New("mast/admin: Address is required")
	}
	conn, err := rpc.DialTLS(cfg.Address, cfg.Insecure, opts)
	if err != nil {
		return nil, err
	}
	cc := rpc.WithContext(conn, authorize)
	return &Client{
		conn:        conn,
		Admin:       adminv1.NewAdminServiceClient(cc),
		Flags:       mastv1.NewFlagServiceClient(cc),
		Events:      mastv1.NewEventServiceClient(cc),
		Experiments: mastv1.NewExperimentServiceClient(cc),
	}, nil
}

// Close closes the shared connection.
func (c *Client) Close() error { return c.conn.Close() }

// ErrOperatorToken reports a missing or malformed credential before dispatch.
var ErrOperatorToken = errors.New("mast/admin: AsOperator requires an mo_ operator key or a Ward access token for the console app")

type operatorKey struct{}

// A named type keeps context.String from printing the raw token.
type operatorToken string

// AsOperator supplies an mo_ operator key or a Ward access token for the console app.
// Pass the raw token without "Bearer ". The server verifies it and checks roles.
func AsOperator(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, operatorKey{}, operatorToken(token))
}

// Check the wire format only. Authentication belongs to mast.
var credential = regexp.MustCompile(`^(?:mo_[!-~]+|[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)$`)

func authorize(ctx context.Context) (context.Context, error) {
	value, _ := ctx.Value(operatorKey{}).(operatorToken)
	token := string(value)
	if !credential.MatchString(token) {
		return ctx, ErrOperatorToken
	}
	// Discard any delegated identity without changing the caller's metadata.
	md, _ := metadata.FromOutgoingContext(ctx)
	maps.DeleteFunc(md, func(key string, _ []string) bool {
		return strings.HasPrefix(key, "identity-")
	})
	return rpc.WithBearer(metadata.NewOutgoingContext(ctx, md), token), nil
}
