package mast

import (
	"context"
	"crypto/tls"
	"fmt"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// ClientConfig configures a gRPC connection to mast.
type ClientConfig struct {
	Address string
	// Key is the app's mk_ key, sent with every call.
	Key string
	// TLS configures the connection, which uses TLS with the system's
	// certificate authorities when it is nil.
	TLS *tls.Config
	// Insecure connects without TLS, inside a private network only: the key
	// and the events are sent in the clear.
	Insecure bool
	DialOpts []grpc.DialOption
}

// Client wraps typed gRPC stubs for mast's Flag, Event, and Experiment services.
type Client struct {
	conn        *grpc.ClientConn
	Flags       mastv1.FlagServiceClient
	Events      mastv1.EventServiceClient
	Experiments mastv1.ExperimentServiceClient
}

// Dial connects to a mast gRPC server.
func Dial(cfg ClientConfig) (*Client, error) {
	if cfg.Address == "" {
		return nil, fmt.Errorf("mast sdk: address is required")
	}
	opts := make([]grpc.DialOption, 0, len(cfg.DialOpts)+2)
	if cfg.Insecure {
		opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	} else {
		opts = append(opts, grpc.WithTransportCredentials(credentials.NewTLS(cfg.TLS)))
	}
	if cfg.Key != "" {
		opts = append(opts, grpc.WithChainUnaryInterceptor(bearerInterceptor(cfg.Key)))
	}
	opts = append(opts, cfg.DialOpts...)
	conn, err := grpc.NewClient(cfg.Address, opts...)
	if err != nil {
		return nil, err
	}
	return NewClient(conn), nil
}

// NewClient wraps an existing gRPC connection.
func NewClient(conn *grpc.ClientConn) *Client {
	return &Client{
		conn:        conn,
		Flags:       mastv1.NewFlagServiceClient(conn),
		Events:      mastv1.NewEventServiceClient(conn),
		Experiments: mastv1.NewExperimentServiceClient(conn),
	}
}

// Close closes the underlying gRPC connection.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

func bearerInterceptor(key string) grpc.UnaryClientInterceptor {
	authVal := "Bearer " + key
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", authVal)
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}
