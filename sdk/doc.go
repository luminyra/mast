// Package mast is the Go SDK for backend services integrating with the mast
// feature flag, experimentation, and event hub service.
//
// Typical usage wires a live *vane.Flags instance to mast's control plane and
// sends exposures and custom business events asynchronously in batches:
//
//	client, _ := mast.Dial(mast.ClientConfig{Address: "mast.internal:9090", Key: os.Getenv("MAST_KEY")})
//	defer client.Close()
//
//	reporter := mast.NewReporter(client, mast.ReporterConfig{AppID: "demo", Env: "prod"})
//	flags, _ := vane.New(vane.Document{}, vane.Options{Observe: reporter.Observe})
//	syncer := mast.NewSyncer(client, flags, mast.SyncConfig{
//	    AppID: "demo", Env: "prod", Service: "checkout", CachePath: "/var/cache/mast/flags.json",
//	})
//
// Events are the functions told of mast's own events, such as a published
// release: by Webhook at the app's webhook URL, or by NewConsumer over NATS.
package mast
