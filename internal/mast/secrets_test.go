package mast

import (
	"context"
	"io"
	"testing"

	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf/conftest"
)

// No secret of the configuration shows in the log or in an error, whether it
// is right, malformed or of the wrong type.
func TestHidesSecrets(t *testing.T) {
	noVars := func(string) (string, bool) { return "", false }
	conftest.HidesSecrets(t, conftest.Secrets[Config]{
		Program: Program(noVars, io.Discard),
		Encode:  toml.Marshal,
		Config: `
http.addr = "127.0.0.1:0"
grpc.addr = "127.0.0.1:0"
internal.addr = "127.0.0.1:0"
auth = { issuer = "https://ward.test", gateway_secrets = ["BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="] }
database.url = "postgres://mast:hunter2@127.0.0.1:1/mast"
nats.url = "nats://nats:hunter2@127.0.0.1:1"
events.enabled = true
operators.ops = "mo_1"

[[apps]]
id = "shop"
keys = ["mk_1"]
read_keys.prod = ["mr_AbCdEfGhIjKlMnOpQrStUvWxYz-_0001"]
webhook = { url = "https://user:hunter2@shop.test/hook", secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", events = ["flag.*"] }
`,
		Run: func(ctx context.Context, args []string, out io.Writer) error {
			return Run(ctx, args, Options{Log: out, Lookup: noVars})
		},
	})
}
