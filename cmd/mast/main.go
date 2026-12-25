// Command mast is the feature flag, A/B experimentation, and event hub service
// of the Luminyra platform.
//
//	mast -config deploy/mast.toml        serve
//	mast check -config deploy/mast.toml  validate configuration and exit
//	mast key [-read-only|-operator]      generate an mk_ app key, or an mr_ read-only or mo_ operator key
//	mast user delete APP [ID...] [-yes]  delete users that ward deleted and mast missed
//	mast user status APP                 deletions under way, and flag rules that name deleted users
//	mast version                         print the version
//
// MAST_CONFIG names the configuration file too, deploy/mast.toml is the
// default, and MAST_ variables override it. Run mast -h for all of them.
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
	"github.com/luminyra/ward/sdk/leavers"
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
		return check(ctx, args[1:], stdout, lookup)
	case "key":
		return genKey(args[1:], stdout)
	case "user":
		return user(ctx, args[1:], stdout, lookup)
	case "version":
		_, err := fmt.Fprintln(stdout, srv.Version())
		return err
	}
	return mast.Run(ctx, args, mast.Options{Version: srv.Version(), Lookup: lookup})
}

func check(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	cfg, err := mast.Load(args, lookup, stdout)
	if err != nil {
		return err
	}
	for _, w := range cfg.Warnings(ctx) {
		if _, err := fmt.Fprintln(stdout, "warning:", w); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(stdout, "configuration ok: %d apps\n", len(cfg.Apps))
	return err
}

// user takes "delete APP [ID...]" or "status APP", and the flags after them.
func user(ctx context.Context, args []string, stdout io.Writer, lookup func(string) (string, bool)) error {
	usage := srv.UsageError(errors.New("usage: mast user delete APP [ID...] [-yes] [flags], or mast user status APP [flags]"))
	if len(args) == 0 || args[0] != "delete" && args[0] != "status" {
		return usage
	}
	app, ids, yes, flags, err := leavers.Args(args[1:])
	o := mast.Options{Version: srv.Version(), Lookup: lookup}
	switch {
	case err != nil, args[0] == "status" && (len(ids) > 0 || yes):
		return usage
	case args[0] == "status":
		return mast.UserStatus(ctx, flags, o, app, stdout)
	}
	return mast.EraseUsers(ctx, flags, o, app, ids, yes, stdout)
}

func genKey(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("key", flag.ContinueOnError)
	fs.SetOutput(stdout)
	operator := fs.Bool("operator", false, "generate an operator key (mo_) instead of an app key (mk_)")
	readOnly := fs.Bool("read-only", false, "generate a read-only key (mr_), which syncs, evaluates and reports but publishes nothing")
	if err := fs.Parse(args); err != nil {
		return srv.UsageError(err)
	}
	if fs.NArg() > 0 {
		return srv.UsageError(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if *operator && *readOnly {
		return srv.UsageError(errors.New("-operator and -read-only exclude each other"))
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return err
	}
	prefix := "mk_"
	switch {
	case *operator:
		prefix = "mo_"
	case *readOnly:
		prefix = "mr_"
	}
	_, err := fmt.Fprintln(stdout, prefix+base64.RawURLEncoding.EncodeToString(raw[:]))
	return err
}
