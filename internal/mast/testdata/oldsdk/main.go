// Command oldsdk is a backend with the SDK of mast v0.1.0, the first released,
// for the tests of a mast that has it as a client: a module of its own, since
// mast's has the SDK of now. For each line on its standard input it answers with
// how often it has polled, the release it has, and whether the flag pay is on.
package main

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	mast "github.com/luminyra/mast/sdk"
	"github.com/luminyra/vane"
	"google.golang.org/grpc"
)

func main() {
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(address, key string) error {
	var polls atomic.Int64
	client, err := mast.Dial(mast.ClientConfig{Address: address, Key: key, Insecure: true},
		grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
			if strings.HasSuffix(method, "/PollRelease") {
				polls.Add(1)
			}
			return invoker(ctx, method, req, reply, cc, opts...)
		}))
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	flags, err := vane.New(vane.Document{}, vane.Options{})
	if err != nil {
		return err
	}
	syncer := mast.NewSyncer(client, flags, mast.SyncConfig{AppID: "shop", InstanceID: "old", Logger: slog.New(slog.DiscardHandler)})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = syncer.Run(ctx) }()
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		fmt.Printf("%d v%d %v\n", polls.Load(), syncer.Version(), flags.Bool(ctx, "pay", false))
	}
	return nil
}
