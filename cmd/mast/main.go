// Command mast is the feature flag, A/B experimentation, and event hub service
// of the Luminyra platform.
//
//	mast -config deploy/mast.toml        serve
//	mast check -config deploy/mast.toml  validate configuration and exit
//	mast key -operator                   generate an operator's key, mo_, for [operators]
//	mast keygen                          generate a key for [secrets]
//	mast import OLD.toml [-yes]          move the apps of a configuration file from before they were in the database into it, once
//	mast user delete APP [ID...] [-yes]  delete users that ward deleted and mast missed
//	mast user status APP                 deletions under way, and flag rules that name deleted users
//	mast version                         print the version
//
// MAST_CONFIG names the configuration file too, deploy/mast.toml is the
// default, and MAST_ variables override it. Run mast -h for all of them.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/luminyra/mast/internal/application/settings"
	"github.com/luminyra/mast/internal/mast"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/sdk/go/leavers"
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
		if len(args) < 2 || strings.TrimLeft(args[1], "-") != "operator" {
			return srv.UsageError(errors.New("mast key -operator makes an operator's key; the keys of apps are made in the console"))
		}
		if len(args) > 2 {
			return srv.UsageError(fmt.Errorf("unexpected argument %q", args[2]))
		}
		_, err := fmt.Fprintln(stdout, settings.GenerateKey("mo_"))
		return err
	case "keygen":
		return mast.Keygen(stdout)
	case "import":
		return mast.Import(ctx, args[1:], mast.Options{Version: srv.Version(), Lookup: lookup}, stdout)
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
	_, err = fmt.Fprintln(stdout, "configuration ok")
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
