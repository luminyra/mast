// Command mast is the feature flag, A/B experimentation, and event hub service
// of the Luminyra platform.
//
//	mast -config deploy/mast.toml        serve
//	mast check -config deploy/mast.toml  validate configuration and exit
//	mast key [-operator]                 generate an mk_ app key or mo_ operator key
//	mast version                         print the version
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/luminyra/mast/internal/mast"
	"github.com/luminyra/srv"
)

func main() {
	srv.Main(func(ctx context.Context) error { return run(ctx, os.Args[1:], os.Stdout, nil) })
}

func run(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "check":
		return check(args[1:], stdout, lookup)
	case "key":
		return genKey(args[1:], stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, srv.Version())
		return err
	}
	return mast.Run(ctx, args, mast.Options{Version: srv.Version(), Lookup: lookup})
}

func check(args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	cfg, err := mast.Load(args, lookup, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "configuration ok: %d apps\n", len(cfg.Apps))
	return err
}

func genKey(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("key", flag.ContinueOnError)
	fs.SetOutput(stdout)
	operator := fs.Bool("operator", false, "generate an operator key (mo_) instead of an app key (mk_)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	prefix := "mk_"
	if *operator {
		prefix = "mo_"
	}
	_, err := fmt.Fprintln(stdout, prefix+base64.RawURLEncoding.EncodeToString(raw[:]))
	return err
}
