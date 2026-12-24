package mast

import (
	"errors"

	mastv1 "github.com/luminyra/mast/api/gen/go/mast/v1"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
)

// ClientConfig says how a backend reaches mast. Its tags let
// github.com/luminyra/conf and TOML decoders fill it.
type ClientConfig struct {
	// Address is mast's gRPC address: host:port, or disc:///mast with a discoverer.
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"mast's gRPC address, host:port or disc:///mast"`
	// Key is the app's key, sent with every call: a read-only one, mr_, of
	// the environment that Syncer and Reporter are set to, or one that may
	// also publish, mk_.
	Key string `toml:"key" json:"key" env:"KEY" secret:"true" required:"true" usage:"the app's mr_ or mk_ key"`
	// Insecure connects without TLS, inside a private network only: the key
	// and the events are sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"connect without TLS, inside a private network only"`
}

// Client wraps typed gRPC stubs for mast's Flag, Event, and Experiment
// services. It is safe for concurrent use.
type Client struct {
	conn        *grpc.ClientConn
	Flags       mastv1.FlagServiceClient
	Events      mastv1.EventServiceClient
	Experiments mastv1.ExperimentServiceClient
}

// Dial returns a client of the mast that cfg names. It connects when first
// used. opts add to the connection, such as interceptors. Statuses come back
// as mast returned them.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect returns a client of the mast that cfg names over a connection that
// github.com/luminyra/trans/rpc dials with opts. It connects when first
// used. cfg.Address may be disc:///mast when opts.Discoverer can resolve it,
// and opts carry the interceptors and stats handlers of the calls, such as
// those that github.com/luminyra/obs/oteltrans.Client returns. The calls use
// TLS, from opts.TLS when it is set, unless cfg.Insecure.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("mast: Address is required")
	}
	if cfg.Key == "" {
		return nil, errors.New("mast: Key is required")
	}
	conn, err := rpc.DialTLS(cfg.Address, cfg.Insecure, opts)
	if err != nil {
		return nil, err
	}
	// The key replaces an authorization that a context carries, such as a
	// user's token: a backend reports and polls as itself.
	cc := rpc.WithKey(conn, cfg.Key)
	return &Client{
		conn:        conn,
		Flags:       mastv1.NewFlagServiceClient(cc),
		Events:      mastv1.NewEventServiceClient(cc),
		Experiments: mastv1.NewExperimentServiceClient(cc),
	}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }
